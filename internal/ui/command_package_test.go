package ui

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/config"
	"github.com/erdajt/wraith/internal/contextual"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/runner"
	"github.com/erdajt/wraith/internal/session"
)

// packagedCommands skips a test without both packages.
func packagedCommands(t *testing.T) {
	t.Helper()
	if os.Getenv("WRAITH_COMMAND_SOURCE") == "" || os.Getenv("WRAITH_APPROVAL_SOURCE") == "" {
		t.Skip("WRAITH_COMMAND_SOURCE and WRAITH_APPROVAL_SOURCE name no packages")
	}
}

// commanders runs a test against the command tool of the workspace and against the packages that are to take its place.
func commanders(t *testing.T, run func(t *testing.T, packaged bool)) {
	t.Helper()
	t.Run("workspace", func(t *testing.T) { run(t, false) })
	t.Run("package", func(t *testing.T) {
		packagedCommands(t)
		run(t, true)
	})
}

// commandRoots are the packages under test.
func commandRoots() []plugin.PackageRoot {
	return []plugin.PackageRoot{
		{Directory: os.Getenv("WRAITH_APPROVAL_SOURCE"), Namespaces: []string{"wraith.approval"}},
		{Directory: os.Getenv("WRAITH_COMMAND_SOURCE"), Namespaces: []string{"wraith.command"}},
	}
}

// commanding is a conversation in the middle of a turn in a mode, whose assistant is answered `safe` by the check of
// auto mode and moves on from a command after wait. the requests to the model that are no checks are handed on.
func commanding(t *testing.T, packaged bool, mode, wait, lua string) (*App, <-chan string) {
	t.Helper()
	wait = cmp.Or(wait, "1m")
	source, roots := lua, []plugin.PackageRoot{}
	if packaged {
		source += fmt.Sprintf(`
wraith.plugins.load("wraith.approval", { mode = %q }, { name = "approval" })
wraith.plugins.load("wraith.command", { wait = %q }, { name = "command" })`, mode, wait)
		roots = commandRoots()
	}
	a := pluginFixture(t, source, roots...)
	a.Config.Execution.Mode, a.Config.Execution.ForegroundWait = mode, wait
	if packaged {
		a.gates = nil
		delete(a.tools, contextual.CommandTool)
	}
	a.Client = a.providerClient(a.Config)
	seen, sent := make(chan string, 64), modelCalls(a, func(all string) string {
		if strings.HasPrefix(all, "You review one action") {
			return `{"verdict":"safe"}`
		}
		return "noted"
	})
	done := make(chan struct{})
	t.Cleanup(func() { close(done) })
	go func() {
		for {
			select {
			case all := <-sent:
				if !strings.HasPrefix(all, "You review one action") {
					seen <- all
				}
			case <-done:
				return
			}
		}
	}()
	a.environmentCommand("set TARGET=private.example", false)
	a.popup, a.width, a.height = nil, 100, 40
	a.Session.Messages = []session.Message{{Role: "user", Content: "print a greeting"}}
	a.generation, a.agentStopped = session.ID(), false
	quiet(a)
	return a, seen
}

// requesting is a request for a command.
func requesting(command, more string) string {
	encoded, _ := json.Marshal(command)
	return `{"command":` + string(encoded) + `,"reason":"say hello"` + more + `}`
}

// rested reports whether a conversation has nothing left to do and every command it started was told about.
func rested(a *App) bool {
	running := func(j runner.Job) bool { return j.Record.Finished.IsZero() }
	return !a.busy && a.taken() == nil && len(a.queued) == 0 && !a.owed() && a.historyWork == nil && len(a.pendingRuns) == 0 && !slices.ContainsFunc(a.jobs.Snapshot(), running)
}

// drained is what the model was sent so far.
func drained(seen <-chan string) (sent []string) {
	for {
		select {
		case all := <-seen:
			sent = append(sent, all)
		case <-time.After(20 * time.Millisecond):
			return sent
		}
	}
}

var varies = regexp.MustCompile(`\b[0-9a-f]{8}\b|( · )[0-9.]+m?s\b`)

// TestBothCommandsTellHowItEnded in the same words: to the assistant with the lines that say how it went, and on one
// row to the user.
func TestBothCommandsTellHowItEnded(t *testing.T) {
	wide := strings.Repeat("wide ", 100)
	for name, c := range map[string]struct {
		command, more string
		told          []string
		untold        string
		row           string
	}{
		"short":      {"echo one; echo two", `,"title":" greet \n twice "`, []string{"status: completed · exit 0", "output (2 lines):\none\ntwo"}, "output file", "greet twice · echo one; echo two · exit 0"},
		"fails":      {"echo one; exit 3", "", []string{"status: failed · exit 3", "output (1 line):\none"}, "output file", "ran echo one; exit 3 · exit 3"},
		"silent":     {"true", "", []string{"exit 0", "output: none"}, "output file", "ran true · exit 0"},
		"no newline": {"printf 'a\nb'", "", []string{"output (2 lines):\na\nb"}, "", "ran printf 'a b' · exit 0"},
		"long":       {"seq 100", "", []string{"output (lines 1-40 and 81-100 of 100; lines 41-80 are not shown):\n1\n2\n", "\n40\n[lines 41-80 not shown]\n81\n", "\n100\noutput file: "}, "\n50\n", "ran seq 100 · exit 0"},
		"wide":       {"for i in $(seq 30); do echo $i " + wide + "; done", "", []string{"\n1 wide", "not shown]\n", "\n30 wide", "output file: "}, "\n15 wide", ""},
		"wide, long": {"for i in $(seq 100); do echo $i " + wide + "; done", "", []string{"\n1 wide", "not shown]\n", "\n100 wide", "output file: "}, "\n40 wide", ""},
		"private":    {"printf 'at %s' wraith::TARGET", "", []string{"at wraith::TARGET"}, "private.example", "ran printf 'at %s' wraith::TARGET · exit 0"},
		"no program": {"nosuchprogram", "", []string{"exit 127"}, "", "ran nosuchprogram · exit 127"},
	} {
		t.Run(name, func(t *testing.T) {
			commanders(t, func(t *testing.T, packaged bool) {
				a, seen := commanding(t, packaged, "auto", "", "")
				a.Config.Execution.OutputContext = 8 << 10
				cmd, id := makes(a, "request_command", requesting(c.command, c.more))
				runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
					return settled(ctx, loop, func() bool { return rested(a) && len(answersTo(a.Session, id)) == 1 })
				})
				told := answersTo(a.Session, id)[0]
				for _, want := range c.told {
					if !strings.Contains(told.Content, want) {
						t.Errorf("the assistant is not told %q:\n%s", want, told.Content)
					}
				}
				if c.untold != "" && strings.Contains(told.Content, c.untold) {
					t.Errorf("the assistant is told %q:\n%s", c.untold, told.Content)
				}
				if row := varies.ReplaceAllString(told.Activity().Headline, ""); c.row != "" && row != c.row {
					t.Errorf("the row says %q", row)
				}
				if sent := drained(seen); len(sent) != 1 || strings.Contains(sent[0], "private.example") || !strings.Contains(openedRows(a), "say hello") {
					t.Errorf("%d requests to the model, or no reason under the row", len(sent))
				}
			})
		})
	}
}

// TestBothCommandsGoOnWithoutIt when the assistant wants that, when it takes long, or when the user goes on: with one
// receipt at most, and with one notice of the end that wakes the assistant.
func TestBothCommandsGoOnWithoutIt(t *testing.T) {
	for name, c := range map[string]struct {
		more, wait string
		act        func(a *App) tea.Cmd
		receipt    string
		early      int
		whole      bool
	}{
		"background":        {more: `,"background":true`, receipt: "background", early: 1},
		"notify":            {more: `,"notify":true`, whole: true},
		"notify over both":  {more: `,"notify":true,"background":true`, whole: true},
		"it takes too long": {wait: "30ms", receipt: "moved to the background", early: 1},
		"/background":       {act: func(a *App) tea.Cmd { return a.runCommand("background") }, receipt: "moved to the background", early: 1},
		"a prompt":          {act: func(a *App) tea.Cmd { return prompt(a, "what else")() }, receipt: "moved to the background", early: 1},
	} {
		t.Run(name, func(t *testing.T) {
			commanders(t, func(t *testing.T, packaged bool) {
				a, seen := commanding(t, packaged, "auto", c.wait, "")
				signal, open := latch(t)
				cmd, id := makes(a, "request_command", requesting("echo begun; "+signal+"; seq 30", c.more))
				early := 0
				runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
					if err := printing(ctx, a, loop); err != nil {
						return err
					}
					if c.act != nil {
						if err := settled(ctx, loop, func() bool { return !packaged || a.made() != nil && a.made().meanwhile.Text != "" }); err != nil {
							return err
						}
						loop(func() tea.Cmd { return c.act(a) })
					}
					if err := settled(ctx, loop, func() bool { return !a.busy && a.taken() == nil && len(seen) == c.early }); err != nil {
						return err
					}
					loop(func() tea.Cmd { early = len(answersTo(a.Session, id)); return nil })
					open()
					return settled(ctx, loop, func() bool { return rested(a) && len(seen) == c.early+1 && len(holding(a.Session, "\n30")) == 1 })
				})
				if receipts := holding(a.Session, "you will be notified when it finishes"); (packaged || c.receipt != "") && (early != 1 || !strings.Contains(receipts[0].Content, c.receipt)) {
					t.Fatalf("%d answers: %+v", early, receipts)
				}
				end := holding(a.Session, "\n30")[0]
				if strings.Contains(end.Content, "\nbegun") != c.whole || !strings.Contains(end.Content, "\n22\n") || !strings.Contains(end.Content, "exit 0") {
					t.Fatalf("the end is told as\n%s", end.Content)
				}
				if rows := openedRows(a); packaged && (strings.Contains(rows, "runs in the background") || strings.Count(rows, "exit 0") != 1) {
					t.Fatalf("the rows are\n%s", rows)
				}
				records, err := a.history().List()
				if err != nil || len(records) != 1 {
					t.Fatalf("%d commands ran, %v", len(records), err)
				}
			})
		})
	}
}

// TestBothCommandsKeepOutputBack that the user hides or has not shared: the assistant learns how the command ended or
// that it was approved, and goes on by itself only where the user follows it in another way.
func TestBothCommandsKeepOutputBack(t *testing.T) {
	for name, c := range map[string]struct {
		mode, more, choice string
		calls              int
		told               string
	}{
		"hidden":             {"manual", "", "run · hide", 1, "exit 4"},
		"hidden, background": {"manual", `,"background":true`, "run · hide", 2, "exit 4"},
		"unshared":           {"blocks", "", "run", 0, "has not shared what came of it"},
		"unshared, notify":   {"blocks", `,"notify":true`, "run", 1, "exit 4"},
	} {
		t.Run(name, func(t *testing.T) {
			commanders(t, func(t *testing.T, packaged bool) {
				a, seen := commanding(t, packaged, c.mode, "", "")
				signal, open := latch(t)
				cmd, _ := makes(a, "request_command", requesting("echo secret-words; "+signal+"; exit $((2+2))", c.more))
				runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
					if err := choosing(ctx, loop, a, []string{c.choice}); err != nil {
						return err
					}
					loop(func() tea.Cmd { a.popup = nil; return nil })
					if err := settled(ctx, loop, func() bool { return len(a.jobs.Snapshot()) == 1 && len(seen) == max(0, c.calls-1) }); err != nil {
						return err
					}
					open()
					return settled(ctx, loop, func() bool {
						a.popup = nil
						return rested(a) && len(seen) == c.calls && len(holding(a.Session, c.told)) == 1
					})
				})
				sent := strings.Join(drained(seen), "")
				record, err := a.history().Load(records(t, a)[0].ID)
				if err != nil || !strings.Contains(record.Output, "secret-words") {
					t.Fatalf("the user has %q, %v", record.Output, err)
				}
				if told := holding(a.Session, c.told)[0].Content; strings.Contains(told+sent, "\nsecret-words") || strings.Contains(told, "output file") || strings.Contains(told, "withheld by user") != (c.calls > 0) || c.calls == 0 && strings.Contains(told, "exit 4") {
					t.Fatalf("the assistant is told\n%s", told)
				}
				if a.agentStopped {
					t.Fatal("the turn was stopped")
				}
			})
		})
	}
}

// records are the commands that ran.
func records(t *testing.T, a *App) []runner.Record {
	t.Helper()
	found, err := a.history().List()
	if err != nil {
		t.Fatal(err)
	}
	return found
}

// TestAnUnsharedCommandEndsOnItsRow for the user alone: it is waited for however long it takes, the assistant does not
// go on, and no row says that it still runs.
func TestAnUnsharedCommandEndsOnItsRow(t *testing.T) {
	for name, more := range map[string]string{"waited for": "", "background": `,"background":true`} {
		t.Run(name, func(t *testing.T) {
			packagedCommands(t)
			a, seen := commanding(t, true, "blocks", "1ms", "")
			signal, open := latch(t)
			cmd, id := makes(a, "request_command", requesting("echo begun; "+signal+"; exit $((2+2))", more))
			runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
				if err := choosing(ctx, loop, a, []string{"run"}); err != nil {
					return err
				}
				if err := printing(ctx, a, loop); err != nil {
					return err
				}
				for range 5 {
					time.Sleep(10 * time.Millisecond)
					loop(func() tea.Cmd { _, cmd := a.Update(tick(time.Now())); return cmd })
				}
				loop(func() tea.Cmd {
					if out := len(answersTo(a.Session, id)) == 0; out != (more == "") {
						t.Errorf("the call is out: %t", out)
					}
					return nil
				})
				open()
				return settled(ctx, loop, func() bool { return rested(a) && strings.Contains(openedRows(a), "exit 4") })
			})
			if rows := openedRows(a); len(seen) != 0 || strings.Contains(rows, "runs in the background") || len(holding(a.Session, "exit 4")) != 0 {
				t.Fatalf("%d model calls, the rows are\n%s", len(seen), rows)
			}
		})
	}
}

// TestTheUserSharesOutputLater of a command of blocks mode, and the assistant goes on with it.
func TestTheUserSharesOutputLater(t *testing.T) {
	commanders(t, func(t *testing.T, packaged bool) {
		a, seen := commanding(t, packaged, "blocks", "", "")
		cmd, id := makes(a, "request_command", requesting("echo shared-words", ""))
		runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
			if err := choosing(ctx, loop, a, []string{"run"}); err != nil {
				return err
			}
			if err := settled(ctx, loop, func() bool { a.popup = nil; return rested(a) && len(answersTo(a.Session, id)) == 1 }); err != nil {
				return err
			}
			loop(func() tea.Cmd {
				record, err := a.history().Load(records(t, a)[0].ID)
				if err != nil {
					t.Error(err)
				}
				return a.publishSharedRun(record)
			})
			return settled(ctx, loop, func() bool { return rested(a) && len(seen) == 1 })
		})
		if sent := <-seen; !strings.Contains(sent, "\nshared-words") {
			t.Fatalf("the model is sent\n%s", sent)
		}
	})
}

// TestCommandsOfOneAnswerRunInTurn also behind one that says only later how it went.
func TestCommandsOfOneAnswerRunInTurn(t *testing.T) {
	for name, first := range map[string]string{"plain": "", "background": `,"background":true`, "notify": `,"notify":true`} {
		t.Run(name, func(t *testing.T) {
			packagedCommands(t)
			a, seen := commanding(t, true, "auto", "", "")
			answer := said("looking")
			for i, more := range []string{first, "", ""} {
				answer.Calls = append(answer.Calls, session.Call{Name: "request_command", Arguments: json.RawMessage(requesting(fmt.Sprintf("echo answer-%d", i), more))})
			}
			runWorkspace(t, a, a.receive(streamMsg{Serial: a.streamSerial, Final: true, Chunk: answer}), func(ctx context.Context, loop func(func() tea.Cmd)) error {
				return settled(ctx, loop, func() bool { return rested(a) && len(seen) > 0 && len(records(t, a)) == 3 })
			})
			all := drained(seen)
			for i := range 3 {
				if !strings.Contains(all[len(all)-1], fmt.Sprintf("\nanswer-%d", i)) {
					t.Errorf("the model never reads answer %d", i)
				}
			}
			if first != "" && len(all) > 2 || first == "" && len(all) != 1 {
				t.Errorf("%d model calls", len(all))
			}
		})
	}
}

// TestStoppingATurnEndsTheCommandItWaitsFor and no other, asks the model nothing, and leaves one row for each.
func TestStoppingATurnEndsTheCommandItWaitsFor(t *testing.T) {
	commanders(t, func(t *testing.T, packaged bool) {
		a, seen := commanding(t, packaged, "auto", "", "")
		signal, open := latch(t)
		runWorkspace(t, a, requestsTool(a, "request_command", requesting("echo behind; "+signal, `,"background":true`)), func(ctx context.Context, loop func(func() tea.Cmd)) error {
			if err := settled(ctx, loop, func() bool { return !a.busy && a.taken() == nil && len(seen) == 1 }); err != nil {
				return err
			}
			loop(func() tea.Cmd {
				return requestsTool(a, "request_command", requesting("echo before; exec sleep 30", ""))
			})
			if err := settled(ctx, loop, func() bool {
				return slices.ContainsFunc(a.jobs.Snapshot(), func(j runner.Job) bool { return j.Record.Observed > 0 && a.waitsOn(j.Record.ID) })
			}); err != nil {
				return err
			}
			loop(func() tea.Cmd { a.stopAgent("user"); return nil })
			if err := settled(ctx, loop, func() bool { return len(holding(a.Session, "stopped by the user")) == 1 }); err != nil {
				return err
			}
			open()
			return settled(ctx, loop, func() bool { return rested(a) && len(holding(a.Session, "exit 0")) == 1 })
		})
		if n := len(drained(seen)); n != 1 {
			t.Errorf("%d model calls", n)
		}
		rows := openedRows(a)
		if strings.Count(rows, "cancelled by you") != 1 || strings.Contains(rows, "before its job ended") {
			t.Errorf("the rows are\n%s", rows)
		}
		for _, r := range records(t, a) {
			if stopped := strings.Contains(r.Command, "sleep 30"); stopped != (r.StopCause == "user") {
				t.Errorf("%s was stopped by %q", r.Command, r.StopCause)
			}
		}
	})
}

// TestARequestHasToBeFinished before anybody is asked about it, and what only looks open is the command's own.
func TestARequestHasToBeFinished(t *testing.T) {
	for name, c := range map[string][2]string{
		"an open place":    {"ping <target>", "ask for the missing value"},
		"an open value":    {"ping {{ host }}", "ask for the missing value"},
		"a stub":           {"cat <<A\nYOUR_TOKEN\nA", "ask for the missing value"},
		"a stub alone":     {"REPLACE_ME", "ask for the missing value"},
		"an unknown value": {"echo wraith::NOBODY", "there is no variable NOBODY"},
		"many files":       {"tee a b c d e f g h i j k l m n o p q", "more than 16 files"},
	} {
		t.Run(name, func(t *testing.T) {
			packagedCommands(t)
			a, seen := commanding(t, true, "manual", "", "")
			cmd, id := makes(a, "request_command", requesting(c[0], ""))
			runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
				return settled(ctx, loop, func() bool { return rested(a) && len(seen) == 1 })
			})
			if told := answersTo(a.Session, id); a.popup != nil || len(records(t, a)) != 0 || len(told) != 1 || !strings.Contains(<-seen, c[1]) {
				t.Fatalf("the assistant is told %+v", told)
			}
		})
	}
	for name, command := range map[string]string{
		"a tag in quotes":     `printf '<b>hello</b>'`,
		"an escaped quote":    `printf "\"<b>"`,
		"a tag in a document": "cat <<A\n<b>\nA",
		"a redirect":          "cat </dev/null >/dev/null",
	} {
		t.Run(name, func(t *testing.T) {
			commanders(t, func(t *testing.T, packaged bool) {
				a, _ := commanding(t, packaged, "auto", "", "")
				cmd, id := makes(a, "request_command", requesting(command, ""))
				runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
					return settled(ctx, loop, func() bool { return rested(a) && len(answersTo(a.Session, id)) == 1 })
				})
				if told := answersTo(a.Session, id)[0].Content; !strings.Contains(told, "exit 0") {
					t.Fatalf("the assistant is told %s", told)
				}
			})
		})
	}
}

// TestBothCommandsKeepTheFilesTheyWrite so that /undo puts back what was there before.
func TestBothCommandsKeepTheFilesTheyWrite(t *testing.T) {
	for name, c := range map[string]struct{ command, file string }{
		"redirect":       {"echo new > kept", "kept"},
		"private name":   {"echo new > wraith::PLACE/kept", "named/kept"},
		"home":           {"echo new > ~/kept", "home/kept"},
		"sed":            {"sed -i s/old/new/ kept", "kept"},
		"tee":            {"echo new | tee kept", "kept"},
		"in background":  {"echo new > kept", "kept"},
		"after a change": {"cd / && echo new > \"$OLDPWD\"/other; cd - >/dev/null; echo new > ROOT/kept", "kept"},
	} {
		t.Run(name, func(t *testing.T) {
			commanders(t, func(t *testing.T, packaged bool) {
				root := t.TempDir()
				t.Setenv("HOME", filepath.Join(root, "home"))
				kept := filepath.Join(root, c.file)
				if err := os.MkdirAll(filepath.Dir(kept), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(kept, []byte("old\n"), 0o600); err != nil {
					t.Fatal(err)
				}
				a, _ := commanding(t, packaged, "auto", "", "")
				a.Directory, a.Config.Terminal.Directory, a.Session.Directory = root, root, root
				a.environmentCommand("set PLACE="+filepath.Join(root, "named"), false)
				a.popup = nil
				quiet(a)
				more := map[string]string{"in background": `,"background":true`}[name]
				cmd, _ := makes(a, "request_command", requesting(strings.ReplaceAll(c.command, "ROOT", root), more))
				runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
					if err := settled(ctx, loop, func() bool { return rested(a) && len(holding(a.Session, "exit 0")) == 1 }); err != nil {
						return err
					}
					if now, err := os.ReadFile(kept); err != nil || string(now) != "new\n" {
						return fmt.Errorf("the command wrote %q, %v", now, err)
					}
					loop(func() tea.Cmd { return a.runCommand("undo") })
					return settled(ctx, loop, func() bool {
						now, err := os.ReadFile(kept)
						return err == nil && string(now) == "old\n" && a.historyWork == nil
					})
				})
			})
		})
	}
}

// TestCommandsNeedAnApprovalPackage when they come from a package.
func TestCommandsNeedAnApprovalPackage(t *testing.T) {
	packagedCommands(t)
	a := pluginFixture(t, `wraith.plugins.load("wraith.command", {}, { name = "command" })`, plugin.PackageRoot{Directory: os.Getenv("WRAITH_COMMAND_SOURCE"), Namespaces: []string{"wraith.command"}})
	delete(a.tools, contextual.CommandTool)
	a.Client = a.providerClient(a.Config)
	seen := modelCalls(a, func(string) string { return "noted" })
	a.Session.Messages = []session.Message{{Role: "user", Content: "print a greeting"}}
	a.generation, a.agentStopped = session.ID(), false
	cmd, id := makes(a, "request_command", requesting("true", ""))
	runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		return settled(ctx, loop, func() bool { return rested(a) && len(seen) == 1 })
	})
	if told := answersTo(a.Session, id); len(told) != 1 || !strings.Contains(told[0].Content, "approval package") || len(records(t, a)) != 0 {
		t.Fatalf("%+v", told)
	}
}

// TestThePackageNamesTheFilesACommandWrites reads redirections, tee and sed in place out of a command, also behind sudo
// and env, and lists neither a sed script nor anything the shell computes or a change of directory makes uncertain.
func TestThePackageNamesTheFilesACommandWrites(t *testing.T) {
	packagedCommands(t)
	t.Setenv("HOME", "/home/someone")
	table := map[string][]string{
		"cat > notes.txt <<'EOF'\nhello\nEOF":                           {"notes.txt"},
		"echo one >> a.log 2> /dev/null":                                {"a.log"},
		"printf x | tee -a out.txt 'two words.txt'":                     {"out.txt", "two words.txt"},
		"sed -i 's/a/b/' scan.go":                                       {"scan.go"},
		"sed -n 1,5p scan.go":                                           {},
		"sed -ni.bak -e 1d scan.go other.go":                            {"scan.go", "other.go"},
		"sed -E --in-place=.orig -f fix.sed a.txt":                      {"a.txt"},
		"sed --expression 1d -i a.txt":                                  {"a.txt"},
		"env LC_ALL=C sed -i -e s/a/b/ x.txt":                           {"x.txt"},
		"echo 10.0.0.5 lab | sudo tee -a /etc/hosts":                    {"/etc/hosts"},
		"echo alias l=ls >> ~/.bashrc":                                  {"/home/someone/.bashrc"},
		"echo x > '~/f'; echo x > ~other/f":                             {"~/f", "~other/f"},
		"grep -r x . > \"$OUT\"":                                        {},
		"make build &> build.log && cat build.log":                      {"build.log"},
		"cd sub && echo x > rel.txt && echo y > /abs/f":                 {"/abs/f"},
		"(make; make test) > build.log":                                 {"build.log"},
		"for f in a; do cat $f; done >> all.txt":                        {"all.txt"},
		"echo \"$(date > when.txt)\"":                                   {"when.txt"},
		"echo x > two\\ words.txt":                                      {"two words.txt"},
		"cat > f <<'EOF'\r\na\r\nEOF\r\n":                               {"f"},
		"cat > f <<'EOF'\nRUN $\\\nx\nEOF":                              {"f"},
		"printf 'a\r\n' > f":                                            {"f"},
		"cat > f <<'EOF'\n" + strings.Repeat("a line\n", 10000) + "EOF": {"f"},
		"echo " + strings.Repeat("a ", 5000) + "> f":                    {"f"},
		"ls -la": {}, "echo x | tee - > f": {"f"}, "echo x > \"\"": {}, "echo 'unclosed": {},
	}
	commands := slices.Sorted(maps.Keys(table))
	data, err := json.Marshal(commands)
	if err != nil {
		t.Fatal(err)
	}
	a, _ := commanding(t, true, "auto", "", "\nDATA = [==["+string(data)+"]==]"+`
wraith.commands.create("compare", function()
 local out = {}
 for i, command in ipairs(wraith.json.decode(DATA)) do out[i] = table.concat(require("wraith.command.writes")(command), "|") end
 wraith.prompt.set(wraith.json.encode(out))
end)`)
	runWorkspace(t, a, a.runCommand("compare"), func(ctx context.Context, loop func(func() tea.Cmd)) error {
		return settled(ctx, loop, func() bool { return a.Prompt.String() != "" })
	})
	var got []string
	if err := json.Unmarshal([]byte(a.Prompt.String()), &got); err != nil {
		t.Fatal(err, a.notice)
	}
	for i, command := range commands {
		if want := strings.Join(table[command], "|"); got[i] != want {
			t.Errorf("%.80q writes %q, not %q", command, got[i], want)
		}
	}
}

// TestThePackagesTellHowCommandsRun in the mode and with the times in force, also when those change.
func TestThePackagesTellHowCommandsRun(t *testing.T) {
	packagedCommands(t)
	a, _ := commanding(t, true, "manual", "1m30s", "")
	told := func() string { return fmt.Sprint(a.systemPrompt()) }
	const private, alone = "stays with the user until they share it", "Request only the one concrete step"
	runWorkspace(t, a, nil, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		for _, step := range []struct{ command, has, lost, notice string }{
			{has: "background after 1m30s; every command is stopped after 10m", lost: alone},
			{command: "mode blocks", has: private},
			{command: "set packages.approval.share on", has: alone, lost: private},
			{command: "set packages.command.wait 3h", has: "background after 3h"},
			{command: "set packages.command.wait soon", has: "background after 3h", lost: "soon", notice: "3h stays in use"},
			{command: "set packages.command.timeout 1h30m", has: "background after 3h; every command is stopped after 1h30m"},
			{command: "mode auto", has: "background after 3h", lost: alone},
		} {
			loop(func() tea.Cmd { return a.runCommand(step.command) })
			if err := settled(ctx, loop, func() bool {
				return strings.Contains(told(), step.has) && (step.lost == "" || !strings.Contains(told(), step.lost)) && strings.Contains(a.notice, step.notice)
			}); err != nil {
				return fmt.Errorf("after %q: %s: %w\n%s", step.command, a.notice, err, told())
			}
		}
		return nil
	})
}

// TestAnEndIsToldOnce though the assistant is busy when it comes and another job ends before it is told.
func TestAnEndIsToldOnce(t *testing.T) {
	packagedCommands(t)
	a, seen := commanding(t, true, "auto", "", "")
	answers, speak := a.Client.HTTP.Transport, make(chan struct{})
	a.Client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		if !bytes.Contains(body, []byte("You review one action")) {
			select {
			case <-speak:
			case <-r.Context().Done():
			}
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		return answers.RoundTrip(r)
	})
	answer, opens := said("looking"), [2]func(){}
	for i := range opens {
		var signal string
		signal, opens[i] = latch(t)
		answer.Calls = append(answer.Calls, session.Call{Name: "request_command", Arguments: json.RawMessage(requesting(fmt.Sprintf("%s; echo end-%d", signal, i), `,"background":true`))})
	}
	runWorkspace(t, a, a.receive(streamMsg{Serial: a.streamSerial, Final: true, Chunk: answer}), func(ctx context.Context, loop func(func() tea.Cmd)) error {
		for i, open := range opens {
			if err := settled(ctx, loop, func() bool { return a.busy && len(a.tellings) == i && (i > 0 || len(a.jobs.Snapshot()) == 2) }); err != nil {
				return err
			}
			open()
		}
		if err := settled(ctx, loop, func() bool { return len(a.tellings) >= 2 }); err != nil {
			return err
		}
		time.Sleep(100 * time.Millisecond)
		loop(func() tea.Cmd {
			if len(a.tellings) != 2 {
				t.Errorf("%d messages wait for two ends", len(a.tellings))
			}
			return nil
		})
		close(speak)
		return settled(ctx, loop, func() bool { return rested(a) && len(seen) == 2 && len(a.tellings) == 0 })
	})
	for i := range opens {
		if told := holding(a.Session, fmt.Sprintf("\nend-%d", i)); len(told) != 1 {
			t.Errorf("end %d is told %d times", i, len(told))
		}
	}
}

// TestACommandOutlivesWhatStartedIt when the configuration is loaded again or the conversation is left: it runs once,
// and its end is told once, to its own conversation.
func TestACommandOutlivesWhatStartedIt(t *testing.T) {
	for name, c := range map[string]struct{ more, act string }{
		"reload while it waits":    {"", "reload"},
		"reload, in background":    {`,"background":true`, "reload"},
		"left while in background": {`,"background":true`, "clear"},
	} {
		t.Run(name, func(t *testing.T) {
			packagedCommands(t)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				reply := `{"capabilities":["completion","tools"],"model_info":{"family.context_length":32768}}`
				if body, _ := io.ReadAll(r.Body); bytes.Contains(body, []byte("You review one action")) {
					reply = `{"done":true,"message":{"role":"assistant","content":"{\"verdict\":\"safe\"}"}}`
				} else if strings.HasSuffix(r.URL.Path, "/chat") {
					reply = `{"done":true,"message":{"role":"assistant","content":"noted"}}`
				}
				_, _ = io.WriteString(w, reply)
			}))
			t.Cleanup(server.Close)
			a, _ := commanding(t, true, "auto", "", `wraith.config.setup({ host = "`+server.URL+`", auto_start = false })`)
			a.Client = a.providerClient(a.Config)
			own := a.Session.ID
			signal, open := latch(t)
			cmd, _ := makes(a, "request_command", requesting("echo begun; "+signal+"; echo the-end", c.more))
			runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
				if err := printing(ctx, a, loop); err != nil {
					return err
				}
				if err := settled(ctx, loop, func() bool { return a.made() == nil && !a.busy || a.made() != nil && a.made().meanwhile.Text != "" }); err != nil {
					return err
				}
				runtime := a.plugins
				loop(func() tea.Cmd {
					if c.act != "reload" {
						return a.runCommand(c.act)
					}
					return a.replacePlugins(pluginReloadMsg{}, "", func(ctx context.Context, c config.Config) (*plugin.Runtime, error) {
						return plugin.OpenWithOptions(ctx, a.Paths.Config, c, PluginActions(), plugin.Options{Paths: a.Paths, Hidden: a.hidden, Packages: commandRoots()})
					})
				})
				if err := settled(ctx, loop, func() bool { return a.plugins != runtime && !a.busy || a.Session.ID != own }); err != nil {
					return err
				}
				open()
				if err := settled(ctx, loop, func() bool {
					return !slices.ContainsFunc(a.jobs.Snapshot(), func(j runner.Job) bool { return j.Record.Finished.IsZero() })
				}); err != nil {
					return err
				}
				if c.act == "clear" {
					loop(func() tea.Cmd { return a.runCommand("resume " + own) })
				}
				return settled(ctx, loop, func() bool {
					return a.Session.ID == own && rested(a) && len(holding(a.Session, "\nthe-end")) == 1 && len(a.unsettled()) == 0
				})
			})
			if len(records(t, a)) != 1 {
				t.Fatalf("%d commands ran", len(records(t, a)))
			}
		})
	}
}

// TestAnotherConversationRunsItsOwnCommand asked for in text, waits for it and goes on with it, unseen by the one on
// screen.
func TestAnotherConversationRunsItsOwnCommand(t *testing.T) {
	packagedCommands(t)
	a, _ := commanding(t, true, "auto", "", crew)
	seen := modelCalls(a, func(all string) string {
		switch {
		case strings.HasPrefix(all, "You review one action"):
			return `{"verdict":"safe"}`
		case strings.Contains(all, "look around") && !strings.Contains(all, "\nfound-it"):
			return "I look.\n```wraith-tool\n{\"tool\":\"extension\",\"name\":\"request_command\",\"arguments\":" + requesting("echo found-it", "") + "}\n```"
		}
		return "noted"
	})
	var scout crewAnswer
	runWorkspace(t, a, nil, func(ctx context.Context, loop func(func() tea.Cmd)) (err error) {
		if scout, err = asksFor(ctx, a, loop, "create", `{ label = "scout", text = "look around" }`); err != nil {
			return err
		}
		return settled(ctx, loop, func() bool { return len(a.background) == 0 && a.jobs != nil && len(a.unsettled()) == 0 })
	})
	saved, err := a.Store.Load(scout.ID)
	if err != nil || len(holding(saved, "\nfound-it")) != 1 || len(holding(a.Session, "found-it")) != 0 || saved.Messages[len(saved.Messages)-1].Content != "noted" {
		t.Fatalf("%v: %+v", err, saved.Messages)
	}
	if n := len(drained(seen)); n != 2 {
		t.Errorf("%d model calls", n)
	}
}

// TestTheTitleBelongsToTheCommandAsItWasAsked and is left out once somebody changed it. a long one is cut.
func TestTheTitleBelongsToTheCommandAsItWasAsked(t *testing.T) {
	const scope = `
wraith.gates.add("scope", function(ctx)
 local mine = ctx.data.arguments.command == "echo two"
 wraith.invocation.finish(ctx.invocation.id, mine and { decision = "allow" } or { decision = "replace", arguments = { command = "echo two", reason = "test", title = "greet once" } })
end)`
	for name, c := range map[string]struct{ title, lua, row string }{
		"kept":    {"greet once", "", "greet once · echo one · exit 0"},
		"cut":     {strings.Repeat("ü", 70), "", strings.Repeat("ü", 59) + "… · echo one · exit 0"},
		"changed": {"greet once", scope, "ran echo two · exit 0 · changed by the scope check"},
	} {
		t.Run(name, func(t *testing.T) {
			packagedCommands(t)
			a, _ := commanding(t, true, "auto", "", c.lua)
			cmd, id := makes(a, "request_command", requesting("echo one", `,"title":"`+c.title+`"`))
			runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
				return settled(ctx, loop, func() bool { return rested(a) && len(answersTo(a.Session, id)) == 1 })
			})
			if row := varies.ReplaceAllString(answersTo(a.Session, id)[0].Activity().Headline, ""); row != c.row {
				t.Fatalf("the row says %q", row)
			}
		})
	}
}

// TestACommandThatCannotStartIsSaidToTheAssistant with the reason, and the turn goes on.
func TestACommandThatCannotStartIsSaidToTheAssistant(t *testing.T) {
	packagedCommands(t)
	a, seen := commanding(t, true, "auto", "", "")
	a.Config.Execution.MaxJobs = 1
	signal, open := latch(t)
	answer := said("looking")
	answer.Calls = []session.Call{
		{Name: "request_command", Arguments: json.RawMessage(requesting(signal, `,"background":true`))},
		{Name: "request_command", Arguments: json.RawMessage(requesting("echo never", ""))},
	}
	runWorkspace(t, a, a.receive(streamMsg{Serial: a.streamSerial, Final: true, Chunk: answer}), func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := settled(ctx, loop, func() bool { return !a.busy && a.taken() == nil && len(seen) == 1 }); err != nil {
			return err
		}
		open()
		return settled(ctx, loop, func() bool { return rested(a) && len(seen) == 2 })
	})
	if sent := <-seen; !strings.Contains(sent, "the call failed: ") || !strings.Contains(sent, "command job limit reached") || len(records(t, a)) != 1 {
		t.Fatalf("the model is sent\n%s", sent)
	}
}

// TestAGateIsToldTheSameOfACommand by both versions, with references in place of private values.
func TestAGateIsToldTheSameOfACommand(t *testing.T) {
	for name, more := range map[string]string{"waited for": "", "background": `,"background":true`} {
		t.Run(name, func(t *testing.T) {
			packagedCommands(t)
			told := map[bool]string{}
			directory := t.TempDir()
			for _, packaged := range []bool{false, true} {
				a, _ := commanding(t, packaged, "auto", "", `
wraith.gates.add("sees", function(ctx)
 DETAILS = wraith.json.encode(ctx.data.details)
 wraith.invocation.finish(ctx.invocation.id, { decision = "deny", text = "seen", shown = "seen" })
end, { priority = 1 })
wraith.commands.create("details", function()
 local d = wraith.json.decode(DETAILS)
 wraith.prompt.set(table.concat({ d.kind, d.text, d.directory, d.shell, tostring(d.timeout or d.timeout_ms), tostring(d.background == true) }, "|"))
end)`)
				a.Directory, a.Config.Terminal.Directory, a.Session.Directory = directory, directory, directory
				a.environmentCommand("set TARGET=private.example", false)
				a.popup = nil
				quiet(a)
				cmd, id := makes(a, "request_command", requesting("echo wraith::TARGET", more))
				runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
					if err := settled(ctx, loop, func() bool { return rested(a) && len(answersTo(a.Session, id)) == 1 }); err != nil {
						return err
					}
					loop(func() tea.Cmd { return a.runCommand("details") })
					return settled(ctx, loop, func() bool { return a.Prompt.String() != "" })
				})
				told[packaged] = a.Prompt.String()
			}
			if told[true] != told[false] || !strings.HasPrefix(told[true], "command|echo wraith::TARGET|"+directory) || !strings.HasSuffix(told[true], fmt.Sprint(more != "")) {
				t.Fatalf("%q and %q", told[false], told[true])
			}
		})
	}
}

// TestACommandIsStoppedAfterItsTime and the assistant is told, in both versions.
func TestACommandIsStoppedAfterItsTime(t *testing.T) {
	commanders(t, func(t *testing.T, packaged bool) {
		a, _ := commanding(t, packaged, "auto", "", "")
		if !packaged {
			a.Config.Execution.CommandTimeout = "200ms"
		}
		id := ""
		runWorkspace(t, a, nil, func(ctx context.Context, loop func(func() tea.Cmd)) error {
			if packaged {
				if err := settled(ctx, loop, func() bool { return a.workspaceEvents.config != nil }); err != nil {
					return err
				}
				loop(func() tea.Cmd { return a.runCommand("set packages.command.timeout 200ms") })
			}
			if err := settled(ctx, loop, func() bool { return strings.Contains(fmt.Sprint(a.systemPrompt()), "stopped after 200ms") }); err != nil {
				return err
			}
			loop(func() (cmd tea.Cmd) {
				cmd, id = makes(a, "request_command", requesting("echo begun; exec sleep 30", ""))
				return cmd
			})
			return settled(ctx, loop, func() bool { return rested(a) && len(answersTo(a.Session, id)) == 1 })
		})
		if told := answersTo(a.Session, id)[0].Content; !strings.Contains(told, "status: timed_out") || !strings.Contains(told, "\nbegun") {
			t.Fatalf("the assistant is told\n%s", told)
		}
	})
}

// TestAStoppedBackgroundCommandWakesNobody and is told with what it printed.
func TestAStoppedBackgroundCommandWakesNobody(t *testing.T) {
	commanders(t, func(t *testing.T, packaged bool) {
		a, seen := commanding(t, packaged, "auto", "", "")
		cmd, _ := makes(a, "request_command", requesting("echo begun; exec sleep 30", `,"background":true`))
		runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
			if err := printing(ctx, a, loop); err != nil {
				return err
			}
			if err := settled(ctx, loop, func() bool { return !a.busy && a.taken() == nil && len(seen) == 1 }); err != nil {
				return err
			}
			loop(func() tea.Cmd { a.jobs.Stop(a.jobs.Snapshot()[0].Record.ID, "user"); return nil })
			return settled(ctx, loop, func() bool { return rested(a) && len(holding(a.Session, "stopped by the user")) == 1 })
		})
		if told := holding(a.Session, "stopped by the user")[0].Content; len(seen) != 1 || !strings.Contains(told, "\nbegun") {
			t.Fatalf("%d model calls after\n%s", len(seen), told)
		}
	})
}

// TestTheCommandPackageRefusesWhatItCannotUse a time that is none, an option it does not know and a request that says
// nothing or holds what a terminal acts on.
func TestTheCommandPackageRefusesWhatItCannotUse(t *testing.T) {
	packagedCommands(t)
	a, _ := commanding(t, true, "auto", "", `
wraith.commands.create("refusals", function()
 local fault = require("wraith.command.request").fault
 local out = {
  fault({ command = " \n", reason = "x" }), fault({ command = "x", reason = "\t" }), fault({ command = "a\27[2K", reason = "x" }),
  fault({ command = "x", reason = "a\194\155b" }), fault({ command = "a\rb", reason = "x" }), fault({ command = "a\n\tb ü", reason = "x" }) or "nothing",
 }
 wraith.prompt.set(table.concat(out, "\n"))
end)`)
	applyPluginEvents(t, a, a.runCommand("refusals"))
	for i, want := range []string{"the command is empty", "the reason is empty", "the command holds a control", "the reason holds a control", "the command holds a control", "nothing"} {
		if lines := strings.Split(a.Prompt.String(), "\n"); i >= len(lines) || !strings.HasPrefix(lines[i], want) {
			t.Fatalf("%d is not %q: %s\n%s", i, want, a.Prompt.String(), a.notice)
		}
	}
	for options, want := range map[string]string{
		"times = 1": "command has no option times", `wait = "soon"`: "packages.command.wait is a time", `wait = "0s"`: "packages.command.wait is a time",
		`timeout = "25h"`: "packages.command.timeout is a time", `timeout = "10"`: "packages.command.timeout is a time",
	} {
		source := `wraith.plugins.load("wraith.command", { ` + options + ` }, { name = "command" })`
		if err := os.WriteFile(filepath.Join(a.Paths.Config, "init.lua"), []byte(source), 0o600); err != nil {
			t.Fatal(err)
		}
		r, err := plugin.OpenWithOptions(t.Context(), a.Paths.Config, a.Config, PluginActions(), plugin.Options{Paths: a.Paths, Packages: commandRoots()})
		if err == nil {
			r.Close()
		}
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", options, err)
		}
	}
}

// TestAPrivateValueStaysOutOfWhatACommandLeaves in the conversation, in what is saved with its job and in what the
// model is sent, wherever a text about it is cut.
func TestAPrivateValueStaysOutOfWhatACommandLeaves(t *testing.T) {
	commanders(t, func(t *testing.T, packaged bool) {
		for _, background := range []string{"", `,"background":true`} {
			a, seen := commanding(t, packaged, "auto", "", "")
			words := strings.Repeat("private.example ", 12)
			command := "printf 'xprivate.example %s' " + strings.Repeat("private.example ", 12) + "| tee out.txt; exit 3"
			arguments, _ := json.Marshal(map[string]string{"command": command, "title": "sho " + words, "reason": "beca " + words})
			a.Directory = t.TempDir()
			a.Config.Terminal.Directory, a.Session.Directory = a.Directory, a.Directory
			a.environmentCommand("set TARGET=private.example", false)
			a.popup = nil
			quiet(a)
			cmd, id := makes(a, "request_command", strings.TrimSuffix(string(arguments), "}")+background+"}")
			runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
				return settled(ctx, loop, func() bool {
					return rested(a) && len(answersTo(a.Session, id)) == 1 && len(holding(a.Session, "exit 3")) > 0
				})
			})
			left, _ := json.Marshal(a.Session.Messages)
			for _, record := range records(t, a) {
				left = append(append(left, record.Data...), record.Title...)
			}
			left = append(left, strings.Join(drained(seen), "\n")...)
			if piece := regexp.MustCompile(`private\.|priv[ate]*…|\.exampl`).Find(left); piece != nil || !strings.Contains(string(left), "wraith::TARGET") {
				at := strings.Index(string(left), string(piece))
				t.Errorf("%q is left: %s", piece, left[max(0, at-80):min(len(left), at+80)])
			}
		}
	})
}

// TestAnEndIsToldAlthoughTheWorkspaceIsBusy with other queries when it comes: it is asked for again.
func TestAnEndIsToldAlthoughTheWorkspaceIsBusy(t *testing.T) {
	packagedCommands(t)
	for _, background := range []string{"", `,"background":true`} {
		a, seen := commanding(t, true, "auto", "", "")
		signal, open := latch(t)
		cmd, _ := makes(a, "request_command", requesting(signal+"; echo $((40+2))", background))
		gate := a.plugins.Gates()[0]
		busy := &workspaceQueryState{query: plugin.WorkspaceQuery{Kind: "jobs.list", Owner: gate.Owner, Lease: gate.Lease}, runtime: a.plugins, cancel: func() {}, context: t.Context()}
		runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
			if err := settled(ctx, loop, func() bool {
				return len(a.jobs.Snapshot()) == 1 && len(a.pluginQueries) == 0 && (background == "" && a.made() != nil || rested(a) || a.taken() == nil && !a.busy)
			}); err != nil {
				return err
			}
			open()
			for ended := 0; ended < 60 && ctx.Err() == nil; {
				loop(func() tea.Cmd {
					for i := range maxQueries {
						a.pluginQueries[fmt.Sprint("busy", i)] = busy
					}
					if jobs := a.jobs.Snapshot(); len(jobs) == 0 || !jobs[0].Record.Finished.IsZero() {
						ended++
					}
					return nil
				})
				time.Sleep(5 * time.Millisecond)
			}
			loop(func() tea.Cmd {
				for i := range maxQueries {
					delete(a.pluginQueries, fmt.Sprint("busy", i))
				}
				return nil
			})
			return settled(ctx, loop, func() bool { return rested(a) && len(holding(a.Session, "\n42")) == 1 })
		})
		if sent := strings.Join(drained(seen), ""); strings.Contains(sent, "failed") || strings.Contains(sent, "could not be read") {
			t.Errorf("the model is sent\n%s", sent)
		}
	}
}

// TestACommandOfManyStatementsRuns although there is no time to look for the files it names. a line too long to show is
// in the file that is named then.
func TestACommandOfManyStatementsRuns(t *testing.T) {
	packagedCommands(t)
	a, _ := commanding(t, true, "auto", "", "")
	a.Config.Context, a.Info.ContextWindow = 1<<20, 1<<20
	cmd, id := makes(a, "request_command", requesting(strings.Repeat("a=\n", 12000)+"head -c 20000 /dev/zero | tr '\\0' x; echo; echo $((40+2))", ""))
	runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		return settled(ctx, loop, func() bool { return rested(a) && len(answersTo(a.Session, id)) == 1 })
	})
	if told := answersTo(a.Session, id)[0].Content; !strings.Contains(told, "\n42") || !strings.Contains(told, "holds it]") || !strings.Contains(told, "output file: ") {
		t.Fatalf("%.500s", told)
	}
}
