package ui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/config"
	"github.com/erdajt/wraith/internal/runner"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/shell"
)

// workingIn is a working conversation whose commands run in a folder that holds notes.txt.
func workingIn(t *testing.T) (*App, <-chan string, string) {
	t.Helper()
	a, sent := working(t)
	a.Directory = config.Resolved(t.TempDir())
	a.Config.Terminal.Directory = a.Directory
	notes := filepath.Join(a.Directory, "notes.txt")
	if err := os.WriteFile(notes, []byte("before\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	return a, sent, notes
}

// holds takes the place of other work on the file history until it is let go.
func holds(a *App) (release func() tea.Cmd) {
	a.historyWork = &historyOperation{owner: a.conversation}
	return func() tea.Cmd {
		a.historyWork = nil
		return a.advance()
	}
}

// TestTheFilesOfAPackagesJobAreKept shares their rows in the save that holds the reply, and puts them back.
func TestTheFilesOfAPackagesJobAreKept(t *testing.T) {
	a, sent, notes := workingIn(t)
	private(a, "PART=made")
	a.popup = nil
	cmd, id := makes(a, "work", `{"command":"echo after > notes.txt; echo new > wraith::PART.txt; echo home > ./~","writes":["notes.txt","wraith::PART.txt","./notes.txt","~"]}`)
	torn := false
	rows := func(s session.Session) (rows []session.Message) {
		for _, m := range s.Messages {
			if m.Evidence != nil && m.Evidence.Kind == "wrote" {
				rows = append(rows, m)
			}
		}
		return rows
	}
	runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := settled(ctx, loop, func() bool {
			saved, err := a.Store.Load(a.Session.ID)
			torn = torn || err == nil && len(rows(saved)) != 3*len(answersTo(saved, id))
			return len(sent) == 1 && !a.busy && len(a.pendingRuns) == 0
		}); err != nil {
			return err
		}
		if now, _ := os.ReadFile(notes); string(now) != "after\n" {
			return errors.New("the command did not write")
		}
		loop(func() tea.Cmd { return takeBack(a) })
		return settled(ctx, loop, func() bool { return a.historyWork == nil })
	})
	if now, _ := os.ReadFile(notes); string(now) != "before\n" {
		t.Errorf("undo left %q", now)
	}
	for _, made := range []string{"made.txt", "~"} {
		if _, err := os.Stat(filepath.Join(a.Directory, made)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("undo left %s, which the command made", made)
		}
	}
	told := rows(a.Session)
	if torn || len(told) != 3 || told[0].Evidence.Target != notes || !strings.Contains(told[1].Evidence.Title, "wraith::PART.txt") || strings.Contains(told[1].Content, "made.txt") {
		t.Fatalf("torn %v, rows %+v", torn, told)
	}
	if len(a.wrote) != 0 || strings.HasPrefix(a.notice, "beside") {
		t.Fatalf("%v %s", a.wrote, a.notice)
	}
}

// TestAPackageRunsALongCommand that writes a file out of 100 KiB of its own text, which a package can read as a shell
// does, and puts the file back.
func TestAPackageRunsALongCommand(t *testing.T) {
	a, sent, notes := workingIn(t)
	text := strings.Repeat(strings.Repeat("a line of text ", 8)+"\n", 100<<10/121+1)
	command := "cat > notes.txt <<'END'\n" + text + "END"
	if source, err := shell.Parse(command); err != nil || len(source.Commands) != 1 {
		t.Fatalf("%+v, %v", source, err)
	}
	a.Config.Context, a.Info.ContextWindow = 1<<20, 1<<20
	arguments, err := json.Marshal(map[string]any{"command": command, "writes": []string{"notes.txt"}})
	if err != nil {
		t.Fatal(err)
	}
	cmd, _ := makes(a, "work", string(arguments))
	runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := settled(ctx, loop, func() bool { return len(sent) == 1 && !a.busy && len(a.pendingRuns) == 0 }); err != nil {
			return err
		}
		if now, _ := os.ReadFile(notes); string(now) != text {
			return fmt.Errorf("the file holds %d bytes", len(now))
		}
		loop(func() tea.Cmd { return takeBack(a) })
		return settled(ctx, loop, func() bool { return a.historyWork == nil })
	})
	if now, _ := os.ReadFile(notes); string(now) != "before\n" {
		t.Fatalf("undo left %d bytes", len(now))
	}
}

// TestAJobRunsUntilItsFilesAreLookedAt tells nobody that it ended before, and then tells it once.
func TestAJobRunsUntilItsFilesAreLookedAt(t *testing.T) {
	a := pluginFixture(t, starter)
	a.Config.Terminal.Directory = config.Resolved(t.TempDir())
	signal, open := latch(t)
	var release func() tea.Cmd
	runWorkspace(t, a, a.runCommand(`begin { command = "`+signal+`; echo a > a.txt; exit 3", writes = { "a.txt" }, data = { n = 7 } }`), func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := settled(ctx, loop, func() bool { return len(a.jobs.Snapshot()) == 1 && a.historyWork == nil }); err != nil {
			return err
		}
		loop(func() tea.Cmd { release = holds(a); return nil })
		open()
		if err := settled(ctx, loop, func() bool { return !a.jobs.Snapshot()[0].Record.Finished.IsZero() }); err != nil {
			return err
		}
		loop(func() tea.Cmd {
			a.drainJobs()
			a.workspaceEvents.runtime = nil
			a.observeWorkspaceServices()
			items := a.workspaceEvents.pending["jobs_changed"]["items"].([]any)
			id := a.jobs.Snapshot()[0].Record.ID
			if len(items) != 1 || items[0].(map[string]any)["running"] != true || items[0].(map[string]any)["status"] != "running" || items[0].(map[string]any)["exit_code"] != 0 {
				t.Errorf("%+v", items)
			}
			if len(a.unsettled()) != 0 || a.forgetJob("starter", id) == nil || len(a.workspaceEvents.removed) != 0 || strings.Contains(a.notice, "ended") {
				t.Errorf("the job was told of too early: %s", a.notice)
			}
			return release()
		})
		return settled(ctx, loop, func() bool { return strings.Contains(a.notice, "ended starter 3 7") })
	})
	if kept := a.unsettled(); len(kept) != 1 || len(a.capturedJobs) != 0 {
		t.Fatalf("%+v %v", kept, a.capturedJobs)
	}
}

// TestAStartWaitsForOtherWorkOnFiles starts the job afterwards, unless its call is not out any more.
func TestAStartWaitsForOtherWorkOnFiles(t *testing.T) {
	for name, meanwhile := range map[string]func(*App) tea.Cmd{
		"nothing": func(*App) tea.Cmd { return nil },
		"a stop":  func(a *App) tea.Cmd { a.stopAgent("user"); return nil },
		"reload":  func(a *App) tea.Cmd { return a.runCommand("reload") },
		"a new value": func(a *App) tea.Cmd {
			private(a, "TEXT=changed")
			return nil
		},
		"other checks": func(a *App) tea.Cmd { a.gates = append(a.gates, gate{name: "new"}); return nil },
		"a prompt": func(a *App) tea.Cmd {
			a.Prompt.Set("something else")
			return a.submit()
		},
	} {
		t.Run(name, func(t *testing.T) {
			a, sent, notes := workingIn(t)
			private(a, "TEXT=after")
			a.popup = nil
			cmd, id := makes(a, "work", `{"command":"echo wraith::TEXT > notes.txt","writes":["notes.txt"]}`)
			release := holds(a)
			runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
				if err := settled(ctx, loop, func() bool { return len(a.waitingJobs) == 1 }); err != nil {
					return err
				}
				runtime := a.plugins
				loop(func() tea.Cmd { return meanwhile(a) })
				if err := settled(ctx, loop, func() bool { return name != "reload" || a.plugins != runtime }); err != nil {
					return err
				}
				loop(release)
				return settled(ctx, loop, func() bool {
					return a.historyWork == nil && len(a.waitingJobs) == 0 && len(a.pluginQueries) == 0 && len(answersTo(a.Session, id)) == 1 && !a.busy
				})
			})
			records, err := a.history().List()
			now, _ := os.ReadFile(notes)
			if written := map[string]string{"nothing": "after\n", "a new value": "changed\n"}[name]; written != "" {
				if err != nil || len(records) != 1 || string(now) != written || len(sent) != 1 {
					t.Fatalf("%+v %q %d %v", records, now, len(sent), err)
				}
				return
			}
			if name == "a prompt" {
				if history, err := a.Store.FileHistory(a.Session.ID); err != nil || len(history.Records) != 0 || len(sent) != 1 {
					t.Fatalf("the prompt left %+v and was sent %d times: %v", history.Records, len(sent), err)
				}
			} else if history, err := a.Store.FileHistory(a.Session.ID); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("the dropped start left %+v %v", history.Records, err)
			}
			if err != nil || len(records) != 0 || string(now) != "before\n" {
				t.Fatalf("the job started after %s: %+v %q %v", name, records, now, err)
			}
		})
	}
}

// TestACallStartsNoJobAfterItsChecksChanged although it was allowed to and has started one before.
func TestACallStartsNoJobAfterItsChecksChanged(t *testing.T) {
	a := pluginFixture(t, `
local function guard()
 wraith.gates.remove("guard")
 wraith.gates.add("guard", function(ctx) wraith.invocation.finish(ctx.invocation.id, { decision = "allow" }) end)
end
wraith.gates.add("guard", function() end)
guard()
wraith.tools.register("twice", {
 description = "twice", inline = true, long = true, parameters = { type = "object" },
 run = function(ctx)
  local id = ctx.invocation.id
  wraith.jobs.start({ command = "true" }, function(first)
   guard()
   wraith.jobs.start({ command = "true" }, function(second)
    wraith.invocation.finish(id, tostring(first.data.ok) .. ", then " .. (second.data.ok and "again" or second.data.error.message))
   end)
  end)
 end,
})`)
	a.gates = nil
	modelCalls(a, func(string) string { return "noted" })
	a.generation, a.agentStopped = session.ID(), false
	cmd, id := makes(a, "twice", `{}`)
	runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		return settled(ctx, loop, func() bool { return !a.busy && len(answersTo(a.Session, id)) == 1 })
	})
	if told := answersTo(a.Session, id)[0].Content; !strings.Contains(told, "true, then the checks changed before the command started") {
		t.Fatal(told)
	}
}

// TestNoJobStartsWhileItsCallIsPrepared leaves nothing that ran for a call the gate then refuses.
func TestNoJobStartsWhileItsCallIsPrepared(t *testing.T) {
	a := pluginFixture(t, `
wraith.gates.add("guard", function(ctx)
 wraith.invocation.finish(ctx.invocation.id, { decision = "deny", text = "refused: " .. ctx.data.details.text })
end)
wraith.tools.register("early", {
 description = "early", inline = true, parameters = { type = "object" },
 prepare = function(ctx)
  wraith.jobs.start({ command = "true" }, function(started)
   wraith.invocation.finish(ctx.invocation.id, { details = { kind = "text", text = started.data.ok and "it ran" or started.data.error.message } })
  end)
 end,
 run = function(ctx) wraith.invocation.finish(ctx.invocation.id, "done") end,
})`)
	a.gates = nil
	modelCalls(a, func(string) string { return "noted" })
	a.generation, a.agentStopped = session.ID(), false
	cmd, id := makes(a, "early", `{}`)
	runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		return settled(ctx, loop, func() bool { return !a.busy && len(answersTo(a.Session, id)) == 1 })
	})
	if told := answersTo(a.Session, id)[0].Content; !strings.Contains(told, "refused: a tool starts commands when it runs") || len(a.jobs.Snapshot()) != 0 {
		t.Fatal(told)
	}
}

// TestAStartDoesNotFollowIntoAnotherConversation leaves nothing in the one that took the place of its own.
func TestAStartDoesNotFollowIntoAnotherConversation(t *testing.T) {
	a := pluginFixture(t, starter)
	told := false
	a.Client.HTTP.Transport = transport(func(*http.Request) (*http.Response, error) { return response(`{"models":[]}`), nil })
	a.Config.Terminal.Directory = config.Resolved(t.TempDir())
	release, before := holds(a), a.Session.ID
	runWorkspace(t, a, a.runCommand(`begin { command = "echo a > a.txt", writes = { "a.txt" } }`), func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := settled(ctx, loop, func() bool { return len(a.waitingJobs) == 1 }); err != nil {
			return err
		}
		loop(func() tea.Cmd { return a.runCommand("clear") })
		if err := settled(ctx, loop, func() bool { return a.Session.ID != before && !a.loading }); err != nil {
			return err
		}
		loop(release)
		return settled(ctx, loop, func() bool {
			told = told || strings.Contains(a.notice, "refused: the conversation went on before the job could start")
			return told && a.historyWork == nil && len(a.waitingJobs) == 0 && len(a.pluginQueries) == 0
		})
	})
	for _, id := range []string{before, a.Session.ID} {
		if history, err := a.Store.FileHistory(id); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("the dropped start left %+v %v", history.Records, err)
		}
	}
	if len(a.jobs.Snapshot()) != 0 {
		t.Error("the job started")
	}
}

// TestAJobWhoseFilesCannotBeKeptDoesNotStart tells the package why, and no private value with it.
func TestAJobWhoseFilesCannotBeKeptDoesNotStart(t *testing.T) {
	a := pluginFixture(t, starter)
	a.Directory = config.Resolved(t.TempDir())
	a.Config.Terminal.Directory = a.Directory
	private(a, "FOLDER=private-name")
	a.popup = nil
	if err := errors.Join(os.Mkdir(filepath.Join(a.Directory, "private-name"), 0o700), os.Symlink("elsewhere", filepath.Join(a.Directory, "link"))); err != nil {
		t.Fatal(err)
	}
	runWorkspace(t, a, nil, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		for writes, want := range map[string]string{
			`{ "wraith:" .. ":FOLDER" }`: "refused: capture command output " + a.Directory + "/wraith::FOLDER",
			`{ "wraith:" .. ":NOBODY" }`: "refused: ",
			`{ "../notes.txt" }`:         "refused: file capture cannot resolve parent traversal",
			`{ "link" }`:                 "refused: capture command output",
			`{ "" }`:                     "invalid path",
			`(function() local many = {} for i = 1, 17 do many[i] = "f" .. i end return many end)()`: "at most 16 files",
		} {
			loop(func() tea.Cmd {
				a.notice = ""
				return a.runCommand(`begin { command = "true", writes = ` + writes + ` }`)
			})
			if err := settled(ctx, loop, func() bool {
				return a.historyWork == nil && strings.Contains(a.notice, want) && !strings.Contains(a.notice, "private-name")
			}); err != nil {
				return errors.Join(err, errors.New(writes))
			}
		}
		return nil
	})
	if records, err := a.history().List(); err != nil || len(records) != 0 || len(a.jobs.Snapshot()) != 0 {
		t.Fatalf("%v %v", records, err)
	}
}

// TestAJobACrashInterruptedWaitsForItsFiles tells its package once the user has settled what it left behind.
func TestAJobACrashInterruptedWaitsForItsFiles(t *testing.T) {
	a, history := historyRecoveryFixture(t, "printed")
	paths := []string{}
	for _, record := range history.Records {
		paths = append(paths, record.Path)
	}
	id := history.Records[0].Action
	record := runner.Record{ID: id, Owner: "starter", Session: a.Session.ID, Command: "true", Directory: a.Directory, Shell: "/bin/sh", Status: "interrupted", ExitCode: -1, Started: time.Now(), Finished: time.Now(), Writes: paths}
	if err := a.history().Save(record); err != nil {
		t.Fatal(err)
	}
	a.pendingRuns = map[string]runner.Record{}
	a.reconcileJobs()
	known := func() bool {
		return slices.ContainsFunc(a.unsettled(), func(r runner.Record) bool { return r.ID == id })
	}
	if a.advance(); known() {
		t.Fatal("the job was told of before its files were read")
	}
	pump(t, a, "the file history", func() bool { return a.historyWork == nil })
	if known() || !strings.Contains(a.notice, "/file-recovery") {
		t.Fatalf("an unresolved job was told of: %s", a.notice)
	}
	a.runCommand("file-recovery")
	pump(t, a, "native recovery inspection", func() bool { return a.historyWork == nil })
	a.menuKey(tea.KeyMsg{Type: tea.KeyEnter})
	a.menuKey(tea.KeyMsg{Type: tea.KeyEnter})
	pump(t, a, "adoption and refreshed readiness", func() bool { return a.historyWork == nil })
	if !known() {
		t.Fatal("the settled job was never told of")
	}
}
