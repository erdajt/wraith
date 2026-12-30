package ui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/variables"
)

// providing answers for the private values out of files in its directory: value holds the text of TOKEN, how says what
// goes wrong. every question is counted in asked.
func providing(directory string) string {
	return fmt.Sprintf(`
local directory = %q
local function read(name)
  local file = io.open(directory .. "/" .. name)
  if not file then return nil end
  local text = file:read("*a")
  file:close()
  return text
end
wraith.standins.provide(function(ctx)
  local count = io.open(directory .. "/asked", "a")
  count:write(ctx.data.session .. " " .. ctx.data.parent .. " " .. ctx.data.directory .. "\n")
  count:close()
  local how = read("how")
  if how == "raise" then error("cannot open the store") end
  if how == "hang" then
    return wraith.invocation.defer(ctx.invocation.id, function() end)
  end
  if how == "much" then
    return wraith.invocation.finish(ctx.invocation.id, { values = { { name = "TOKEN", text = ("x"):rep(20000) } } })
  end
  if how == "none" then return wraith.invocation.finish(ctx.invocation.id, { values = {} }) end
  local answer = { values = { { name = "TOKEN", text = read("value") } }, instructions = "use wraith::TOKEN for the key in " .. ctx.data.session }
  if how == "long" then answer.instructions = ("word "):rep(6000) end
  if how == "circle" then wraith.standins.refresh() end
  if how == "slow" then
    return wraith.timer.start(100, function() wraith.invocation.finish(ctx.invocation.id, answer) end)
  end
  wraith.invocation.finish(ctx.invocation.id, answer)
end)
wraith.commands.create("changed", function() wraith.standins.refresh() end)
`, directory)
}

// provided is a workspace whose private values come from a package, with the first already hidden in setup.
func provided(t *testing.T, more string) (a *App, seen <-chan string, write func(name, text string), asked func() []string) {
	t.Helper()
	directory := t.TempDir()
	write = func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(directory, name), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("value", "first-secret")
	a = fixture(t)
	loadPlugins(t, a, gatedTools+providing(directory)+more)
	a.Client = a.providerClient(a.Config)
	seen = modelCalls(a, func(string) string { return `{"summary":"on it","facts":["the port is 8080"],"missing":[]}` })
	quiet(a)
	asked = func() []string {
		data, _ := os.ReadFile(filepath.Join(directory, "asked"))
		return slices.Collect(strings.Lines(string(data)))
	}
	return a, seen, write, asked
}

// prompt types a prompt and sends it.
func prompt(a *App, text string) func() tea.Cmd {
	return func() tea.Cmd {
		a.Prompt.Set(text)
		return a.submit()
	}
}

// turnOver reports whether the conversation on screen has nothing left to do.
func turnOver(a *App) func() bool {
	return func() bool { return !a.busy && a.admission == nil && !a.owed() }
}

// TestAPackageMayKnowNoPrivateValues for now, and what it said before stays hidden.
func TestAPackageMayKnowNoPrivateValues(t *testing.T) {
	a, seen, write, _ := provided(t, "")
	runWorkspace(t, a, prompt(a, "open first-secret")(), func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := settled(ctx, loop, func() bool { return len(seen) == 1 && turnOver(a)() }); err != nil {
			return err
		}
		write("how", "none")
		loop(prompt(a, "again first-secret"))
		return settled(ctx, loop, func() bool { return len(seen) == 2 && turnOver(a)() })
	})
	for range 2 {
		if all := <-seen; strings.Contains(all, "first-secret") {
			t.Fatal(all)
		}
	}
}

// TestARequestWaitsForThePrivateValues hides a value that was changed right before, in this and in the next
// conversation.
func TestARequestWaitsForThePrivateValues(t *testing.T) {
	a, seen, write, asked := provided(t, "")
	runWorkspace(t, a, nil, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		turn := func(text, want string) error {
			loop(prompt(a, text))
			all := ""
			select {
			case all = <-seen:
			case <-ctx.Done():
				return fmt.Errorf("%q was not sent: %w", text, ctx.Err())
			}
			if strings.Contains(all, "secret") || !strings.Contains(all, want) || !strings.Contains(all, "use wraith::TOKEN for the key") {
				return errors.New(all)
			}
			return settled(ctx, loop, turnOver(a))
		}
		if err := turn("open first-secret", "open wraith::TOKEN"); err != nil {
			return err
		}
		write("value", "second-secret")
		if err := turn("then second-secret and first-secret", "then wraith::TOKEN and wraith::TOKEN"); err != nil {
			return err
		}
		write("value", "third-secret")
		loop(func() tea.Cmd { return a.sessionCommand("clear", "") })
		if err := settled(ctx, loop, func() bool { return !a.loading }); err != nil {
			return fmt.Errorf("the model did not load: %q", a.notice)
		}
		return turn("a new chat with third-secret", "a new chat with wraith::TOKEN")
	})

	if text, _ := a.Variables.Expand("wraith::TOKEN"); text != "third-secret" {
		t.Fatalf("filled in: %q", text)
	}
	questions := asked()
	if last := strings.Fields(questions[len(questions)-1]); last[0] != a.Session.ID || last[len(last)-1] != a.runDirectory() {
		t.Fatalf("the package was asked for %q", last)
	}
}

// TestNothingIsSentWithoutThePrivateValues keeps the prompt while the package fails, and sends it once it does not.
func TestNothingIsSentWithoutThePrivateValues(t *testing.T) {
	for how, why := range map[string]string{"raise": "cannot open the store", "much": "TOKEN is empty, longer than 16 kib"} {
		t.Run(how, func(t *testing.T) {
			a, seen, write, _ := provided(t, "")
			write("how", how)
			runWorkspace(t, a, nil, func(ctx context.Context, loop func(func() tea.Cmd)) error {
				loop(prompt(a, "open first-secret"))
				if err := settled(ctx, loop, func() bool { return a.admission != nil && a.admission.failed }); err != nil {
					return fmt.Errorf("%q: %w", a.notice, err)
				}
				if !strings.Contains(a.notice, why) || strings.Contains(a.notice, "xxx") || len(seen) != 0 {
					return fmt.Errorf("%d sent: %q", len(seen), a.notice)
				}
				write("how", "")
				loop(func() tea.Cmd { return a.sessionCommand("retry", "") })
				return sent(ctx, seen, "open wraith::TOKEN")
			})
		})
	}
}

// TestACallRunsWithThePrivateValuesOfThatMoment fills in a value that was changed after the request was written.
func TestACallRunsWithThePrivateValuesOfThatMoment(t *testing.T) {
	a, seen, write, asked := provided(t, strings.Replace(worker, `register("work"`, `register("perform"`, 1))
	a.generation, a.agentStopped = session.ID(), false
	path := filepath.Join(t.TempDir(), "out")
	runWorkspace(t, a, nil, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := settled(ctx, loop, func() bool { return a.provided.fresh }); err != nil {
			return err
		}
		write("value", "second-secret")
		loop(func() tea.Cmd {
			a.refreshValues()
			cmd, _ := makes(a, "perform", `{"command":"printf %s wraith::TOKEN | tee `+path+`"}`)
			return cmd
		})
		return sent(ctx, seen, "wraith::TOKEN")
	})
	if n := len(asked()); n < 3 {
		t.Fatalf("the request after the call used the values of the call: asked %d times", n)
	}
	if data, _ := os.ReadFile(path); string(data) != "second-secret" {
		t.Fatalf("the command ran with %q: %s", data, a.notice)
	}
}

// TestAPackageFillsAText with the values of the call it acts in, as a shell reads them, and for the conversation on
// screen outside of one.
func TestAPackageFillsAText(t *testing.T) {
	a, seen, write, _ := provided(t, `
said = {}
wraith.tools.register("shell", {
  description = "run a command", inline = true, references = true,
  parameters = { type = "object", properties = { command = { type = "string" } } },
  prepare = function(ctx) wraith.invocation.finish(ctx.invocation.id, { details = { kind = "command", text = ctx.data.arguments.command } }) end,
  run = function(ctx) wraith.invocation.finish(ctx.invocation.id, "ran") end,
})
wraith.gates.add("look", function(ctx)
  wraith.standins.fill({ text = ctx.data.details.text, language = "bash" }, function(filled)
    said[#said + 1] = "gate " .. (filled.data.ok and filled.data.result.text or filled.data.error.code .. " " .. filled.data.error.message)
    wraith.invocation.finish(ctx.invocation.id, { decision = "allow" })
  end)
end)
wraith.commands.create("fill", function(ctx)
  wraith.standins.fill({ text = ctx.argument }, function(filled)
    said[#said + 1] = filled.data.ok and filled.data.result.text or filled.data.error.code .. " " .. filled.data.error.message
    wraith.notify(table.concat(said, " | "))
  end)
end, "fill", { arguments = true })`)
	write("value", "it's one")
	a.generation, a.agentStopped = session.ID(), false
	runWorkspace(t, a, nil, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		loop(func() tea.Cmd {
			cmd, _ := makes(a, "shell", `{"command":"echo wraith::TOKEN"}`)
			return cmd
		})
		if err := sent(ctx, seen, "echo wraith::TOKEN"); err != nil {
			return err
		}
		if err := settled(ctx, loop, turnOver(a)); err != nil {
			return err
		}
		write("value", "it's two")
		said := ""
		for _, step := range []struct{ text, want string }{
			{"key: wraith::TOKEN", "key: it's one"}, {"wraith::GONE", "refused there is no variable GONE"},
		} {
			loop(func() tea.Cmd { return a.runCommand("fill " + step.text) })
			if err := settled(ctx, loop, func() bool { said = a.notice; return strings.Contains(said, step.want) }); err != nil {
				return fmt.Errorf("%q: %w", said, err)
			}
		}
		if want := `gate echo 'it'\''s one' | key: it's one | refused`; !strings.HasPrefix(said, want) {
			return fmt.Errorf("the package was given %q", said)
		}
		return nil
	})
}

// TestATextInACallHasTheValuesOfThatCall although the conversation has newer ones by now.
func TestATextInACallHasTheValuesOfThatCall(t *testing.T) {
	a := fixture(t)
	private(a, "TOKEN=newer.example")
	older := variables.NewSnapshot([]variables.Entry{{Name: "TOKEN", Value: "older.example"}}, nil)
	call := &pendingCall{taken: true, prepared: &preparedCall{variables: older}}
	call.gating.invocation = "one"
	a.calls = []*pendingCall{call}

	for invocation, want := range map[string]string{"one": "older.example", "": "newer.example"} {
		query := plugin.WorkspaceQuery{Invocation: invocation, Options: plugin.WorkspaceOptions{EditText: plugin.EditText{Text: "wraith::TOKEN"}}}
		if got, err := a.filledIn(query); err != nil || got.Text != want {
			t.Errorf("%q: %q, %v", invocation, got, err)
		}
	}
	for language, bare := range map[string]string{"sh": "TOKEN", "": ""} {
		query := plugin.WorkspaceQuery{Options: plugin.WorkspaceOptions{EditText: plugin.EditText{Text: "echo TOKEN", Language: language}}}
		if got, err := a.filledIn(query); err != nil || got.Text != "echo TOKEN" || got.Bare != bare {
			t.Errorf("%q: %+v, %v", language, got, err)
		}
	}
}

// TestAnOldAnswerIsNotUsed takes the values back while the package still answers, and lets nothing start with them.
func TestAnOldAnswerIsNotUsed(t *testing.T) {
	a, seen, write, asked := provided(t, "")
	runWorkspace(t, a, nil, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		loop(func() tea.Cmd {
			cmd := prompt(a, "open second-secret")()
			write("value", "second-secret")
			a.refreshValues()
			return cmd
		})
		if err := sent(ctx, seen, "open wraith::TOKEN"); err != nil {
			return err
		}
		if n := len(asked()); n < 2 {
			return fmt.Errorf("the package was asked %d times", n)
		}

		if err := settled(ctx, loop, turnOver(a)); err != nil {
			return err
		}
		var err error
		loop(func() tea.Cmd {
			a.provided.source, a.provided.fresh = "loaded before", true
			cmd, asks := a.freshValues()
			err = asks
			return cmd
		})
		if !errors.Is(err, errValuesAsked) {
			return errors.New("an answer of the package as it was loaded before is used")
		}
		if err := settled(ctx, loop, func() bool { return a.provided.fresh }); err != nil {
			return err
		}

		write("how", "slow")
		before := len(asked())
		loop(func() tea.Cmd {
			a.refreshValues()
			return a.openValues()
		})
		if err := settled(ctx, loop, func() bool { return len(asked()) > before }); err != nil {
			return err
		}
		write("how", "hang")
		loop(func() tea.Cmd { return a.sessionCommand("clear", "") })
		time.Sleep(200 * time.Millisecond)
		loop(func() tea.Cmd {
			if a.Variables.Known() {
				err = errors.New("the answer for the last conversation is used in a new one")
			}
			return nil
		})
		if errors.Is(err, errValuesAsked) {
			return nil
		}
		return err
	})
}

// TestACompactionWaitsForThePrivateValues writes no memory before they are known, and none when they stay unknown.
func TestACompactionWaitsForThePrivateValues(t *testing.T) {
	for how, want := range map[string]string{"": "", "raise": "private values: ", "long": "context budget"} {
		a, seen, write, _ := provided(t, "")
		for range 12 {
			a.Session.Messages = append(a.Session.Messages, session.Message{Role: "user", Content: "look at second-secret"}, session.Message{Role: "assistant", Content: "done"})
		}
		runWorkspace(t, a, nil, func(ctx context.Context, loop func(func() tea.Cmd)) error {
			if err := settled(ctx, loop, func() bool { return a.provided.fresh }); err != nil {
				return err
			}
			write("value", "second-secret")
			write("how", how)
			loop(func() tea.Cmd {
				a.refreshValues()
				return a.startCompact()
			})
			return settled(ctx, loop, func() bool { return !a.busy })
		})
		if !strings.Contains(a.notice, want) || strings.Contains(a.notice, "secret") {
			t.Errorf("%q: %s", how, a.notice)
		}
		if compacted := a.Session.Summary != ""; compacted != (how == "") {
			t.Errorf("%q: compacted %t: %s", how, compacted, a.notice)
		}
		if how == "raise" && len(seen) != 0 {
			t.Error("a compaction was sent without the private values")
		}
		for range len(seen) {
			if all := <-seen; strings.Contains(all, "second-secret") {
				t.Errorf("a compaction was sent %q", all)
			}
		}
	}
}

// TestAnAgentHasValuesOfItsOwn asks for them with its parent and lets it work.
func TestAnAgentHasValuesOfItsOwn(t *testing.T) {
	a, seen, _, asked := provided(t, "")
	parent := a.Session.ID
	c, first, err := a.startConversation(conversationSpec{Prompt: "agent, open first-secret", Label: "scout"})
	if err != nil {
		t.Fatal(err)
	}
	runWorkspace(t, a, first, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := sent(ctx, seen, "agent, open wraith::TOKEN"); err != nil {
			return err
		}
		return settled(ctx, loop, func() bool { return c.ended })
	})
	if questions := strings.Join(asked(), "\n"); !strings.Contains(questions, c.Session.ID+" "+parent+" ") {
		t.Fatalf("the package was asked for %s", questions)
	}
}

// TestWithoutThePackageNothingIsFilledIn unloads it: the values are gone and stay hidden.
func TestWithoutThePackageNothingIsFilledIn(t *testing.T) {
	a, seen, _, _ := provided(t, "")
	runWorkspace(t, a, nil, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := settled(ctx, loop, func() bool { return a.provided.fresh }); err != nil {
			return err
		}
		loop(func() tea.Cmd {
			a.pluginManifest.Standins = nil
			return prompt(a, "open first-secret")()
		})
		return sent(ctx, seen, "open wraith::TOKEN")
	})
	if _, err := a.Variables.Validate("wraith::TOKEN", true); err == nil {
		t.Fatal("a value is filled in without the package")
	}
}

// TestAPackageThatHangsHoldsTheConversation lets go when the package says that something changed and then answers.
func TestAPackageThatHangsHoldsTheConversation(t *testing.T) {
	a, seen, write, asked := provided(t, "")
	write("how", "hang")
	runWorkspace(t, a, nil, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		loop(prompt(a, "open first-secret"))
		if err := settled(ctx, loop, func() bool { return a.provided.asking != nil && len(asked()) == 1 }); err != nil {
			return err
		}
		time.Sleep(50 * time.Millisecond)
		if len(seen) != 0 || a.admission == nil || a.Variables.Known() {
			return fmt.Errorf("%d sent without an answer", len(seen))
		}
		write("how", "")
		draft := ""
		loop(func() tea.Cmd {
			cmd := a.key(tea.KeyMsg{Type: tea.KeyCtrlC})
			draft = a.Prompt.String()
			return cmd
		})
		loop(func() tea.Cmd { return a.sessionCommand("clear", "") })
		if draft != "open first-secret" {
			return fmt.Errorf("the prompt was not given back: %q, %s", draft, a.notice)
		}
		if err := settled(ctx, loop, func() bool { return !a.loading && a.provided.fresh }); err != nil {
			return fmt.Errorf("a new chat still waits for the old question: %w", err)
		}
		loop(prompt(a, "a new first-secret"))
		return sent(ctx, seen, "a new wraith::TOKEN")
	})
}

// TestAFailureIsToldToWhoeverWaited and to nobody after them: the next prompt, compaction or shell asks again.
func TestAFailureIsToldToWhoeverWaited(t *testing.T) {
	for name, next := range map[string]func(a *App) tea.Cmd{
		"prompt":     func(a *App) tea.Cmd { return prompt(a, "open first-secret")() },
		"compaction": func(a *App) tea.Cmd { return a.startCompact() },
	} {
		t.Run(name, func(t *testing.T) {
			a, seen, write, asked := provided(t, "")
			for range 12 {
				a.Session.Messages = append(a.Session.Messages, session.Message{Role: "user", Content: "look"}, session.Message{Role: "assistant", Content: "done"})
			}
			write("how", "raise")
			runWorkspace(t, a, nil, func(ctx context.Context, loop func(func() tea.Cmd)) error {
				if err := settled(ctx, loop, func() bool {
					return len(asked()) == 1 && a.provided.asking == nil && strings.Contains(a.notice, "cannot open")
				}); err != nil {
					return err
				}
				write("how", "")
				loop(func() tea.Cmd { return next(a) })
				return sent(ctx, seen, "")
			})
		})
	}
}

// TestAShellWaitsForThePrivateValues and has them in its environment.
func TestAShellWaitsForThePrivateValues(t *testing.T) {
	a, _, write, _ := provided(t, `
wraith.commands.create("shell", function()
  local buffer = wraith.terminals.open({ name = "shell", command = { "sh", "-c", 'printf "%s" "$TOKEN"; sleep 60' } })
  wraith.windows.open(buffer, { position = "right" })
end)`)
	a.width, a.height = 100, 30
	write("how", "raise")
	state := func() (p *pane, why string) {
		for _, p = range a.shells {
			why = p.Err
		}
		return p, why
	}
	runWorkspace(t, a, nil, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		loop(func() tea.Cmd { return a.runCommand("shell") })
		if err := settled(ctx, loop, func() bool { _, why := state(); return strings.Contains(why, "cannot open the store") }); err != nil {
			_, why := state()
			return fmt.Errorf("%q, %s: %w", why, a.notice, err)
		}
		write("how", "")
		loop(func() tea.Cmd {
			if a.refreshVariables() == nil {
				t.Error("nothing is known, and it is not said")
			}
			return nil
		})
		return settled(ctx, loop, func() bool { return shows(a, "first-secret") })
	})
	if p, _ := state(); p != nil && p.PTY != nil {
		p.PTY.Close()
	}
}

// TestWithoutAnAnswerThePackageCanGo ends the question and starts what waited for it.
func TestWithoutAnAnswerThePackageCanGo(t *testing.T) {
	a, seen, write, asked := provided(t, `
wraith.commands.create("shell", function()
  wraith.windows.open(wraith.terminals.open({ name = "shell", command = { "sh", "-c", "echo started; sleep 60" } }), { position = "right" })
end)`)
	a.width, a.height = 100, 30
	write("how", "hang")
	runWorkspace(t, a, nil, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := settled(ctx, loop, func() bool { return len(asked()) == 1 }); err != nil {
			return err
		}
		loop(func() tea.Cmd { return a.runCommand("shell") })
		loop(prompt(a, "open stored.example"))
		if err := settled(ctx, loop, func() bool { return len(a.shells) == 1 && a.admission != nil }); err != nil {
			return err
		}
		var question *valuesQuestion
		loop(func() tea.Cmd {
			question = a.provided.asking
			a.pluginManifest.Standins = nil
			return nil
		})
		if err := sent(ctx, seen, "open stored.example"); err != nil {
			return err
		}
		if err := settled(ctx, loop, func() bool { return shows(a, "started") }); err != nil {
			return err
		}
		<-question.done
		return question.err
	})
	for _, p := range a.shells {
		p.PTY.Close()
	}
}

// TestBareEndsAQuestionNobodyAnswers and goes on without private values.
func TestBareEndsAQuestionNobodyAnswers(t *testing.T) {
	a, _, write, asked := provided(t, "")
	write("how", "hang")
	runWorkspace(t, a, nil, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := settled(ctx, loop, func() bool { return len(asked()) == 1 && a.provided.asking != nil }); err != nil {
			return err
		}
		loop(func() tea.Cmd { return a.dropPackages() })
		return settled(ctx, loop, func() bool {
			a.openVariables()
			return a.pluginManifest.Standins == nil && a.provided.asking == nil && a.Variables.Known() && !a.Variables.Any()
		})
	})
}

// TestAWaitingCallDoesNotRunWithAnOldValue when the package says that it changed: allowed or not, and with no gate.
func TestAWaitingCallDoesNotRunWithAnOldValue(t *testing.T) {
	for _, how := range []string{"", "raise", "no gate"} {
		t.Run(how, func(t *testing.T) {
			a, seen, write, asked := provided(t, strings.Replace(worker, `register("work"`, `register("perform"`, 1))
			a.generation, a.agentStopped = session.ID(), false
			path := filepath.Join(t.TempDir(), "out")
			allow := make(chan func() tea.Cmd, 4)
			a.gates = nil
			if how != "no gate" {
				a.gates = []gate{{name: "wait", decide: func(_ context.Context, _ *pendingCall, answer func(decision, error) tea.Cmd) tea.Cmd {
					allow <- func() tea.Cmd { return answer(decision{Verdict: "allow"}, nil) }
					return nil
				}}}
			}
			runWorkspace(t, a, nil, func(ctx context.Context, loop func(func() tea.Cmd)) error {
				if err := settled(ctx, loop, func() bool { return a.provided.fresh }); err != nil {
					return err
				}
				loop(func() tea.Cmd {
					if how == "no gate" {
						a.provided.fresh = false
						write("value", "second-secret")
					}
					cmd, _ := makes(a, "perform", `{"command":"printf %s wraith::TOKEN > `+path+`"}`)
					return cmd
				})
				if how != "no gate" {
					first := <-allow
					write("value", "second-secret")
					write("how", how)
					before := len(asked())
					loop(func() tea.Cmd {
						a.refreshValues()
						return first()
					})
					if err := settled(ctx, loop, func() bool { return len(asked()) > before }); err != nil {
						return err
					}
					if how == "" {
						again := <-allow
						loop(again)
					}
				}
				return settled(ctx, loop, func() bool { return len(seen) > 0 || a.paused() })
			})
			data, _ := os.ReadFile(path)
			if want := map[string]string{"": "second-secret", "raise": "", "no gate": "second-secret"}[how]; string(data) != want {
				t.Fatalf("the command ran with %q, want %q: %s", data, want, a.notice)
			}
		})
	}
}

// TestAPackageThatAsksInCirclesIsStopped and keeps the prompt.
func TestAPackageThatAsksInCirclesIsStopped(t *testing.T) {
	a, seen, write, asked := provided(t, "")
	write("how", "circle")
	runWorkspace(t, a, nil, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		loop(prompt(a, "open first-secret"))
		return settled(ctx, loop, func() bool { return a.admission != nil && a.admission.failed })
	})
	if n := len(asked()); n > 3*valuesRounds || len(seen) != 0 || !strings.Contains(a.notice, "changed again and again") {
		t.Fatalf("asked %d times, %d sent: %s", n, len(seen), a.notice)
	}
}

// TestAPackageThatIsLoadedAgainIsAskedAgain although it was asked before and never answered.
func TestAPackageThatIsLoadedAgainIsAskedAgain(t *testing.T) {
	a, _, write, asked := provided(t, `
local found, shroud = pcall(require, "shroud")
if found then shroud.setup({ { "erdajt/veil.wraith", enabled = false } }) end`)
	write("how", "hang")
	runWorkspace(t, a, nil, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := settled(ctx, loop, func() bool { return len(asked()) == 1 && a.provided.asking != nil }); err != nil {
			return err
		}
		write("how", "")
		loop(func() tea.Cmd { return a.runCommand("reload") })
		return settled(ctx, loop, func() bool { return a.provided.fresh })
	})
}

// TestAConversationShownAgainHasNewValues although they changed while the user looked at an agent.
func TestAConversationShownAgainHasNewValues(t *testing.T) {
	a, seen, write, _ := provided(t, "")
	own := a.shown
	c, first, err := a.startConversation(conversationSpec{Prompt: "look", Label: "scout"})
	if err != nil {
		t.Fatal(err)
	}
	runWorkspace(t, a, first, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := sent(ctx, seen, "look"); err != nil {
			return err
		}
		if err := settled(ctx, loop, func() bool { return c.ended && own.provided.fresh }); err != nil {
			return err
		}
		loop(func() tea.Cmd { return a.watch(c.Session.ID) })
		write("value", "second-secret")
		loop(func() tea.Cmd { return a.runCommand("changed") })
		if err := settled(ctx, loop, func() bool { return own.provided.stale }); err != nil {
			return err
		}
		loop(func() tea.Cmd { return a.watch("") })
		return settled(ctx, loop, func() bool {
			text, _ := a.Variables.Expand("wraith::TOKEN")
			return text == "second-secret"
		})
	})
}

// TestSwitchingConversationsAsksOnce however often the user looks at an agent while the package still answers.
func TestSwitchingConversationsAsksOnce(t *testing.T) {
	a, seen, write, asked := provided(t, "")
	own := a.Session.ID
	c, first, err := a.startConversation(conversationSpec{Prompt: "look", Label: "scout"})
	if err != nil {
		t.Fatal(err)
	}
	runWorkspace(t, a, first, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := settled(ctx, loop, func() bool { return c.ended && a.provided.fresh }); err != nil {
			return err
		}
		write("how", "slow")
		before := strings.Count(strings.Join(asked(), ""), own+"  ")
		loop(func() tea.Cmd {
			a.provided.fresh, a.provided.stale = false, true
			return prompt(a, "open first-secret")()
		})
		for range 2 * valuesRounds {
			loop(func() tea.Cmd { return a.watch(c.Session.ID) })
			loop(func() tea.Cmd { return a.watch("") })
		}
		if err := sent(ctx, seen, "open wraith::TOKEN"); err != nil {
			return err
		}
		if n := strings.Count(strings.Join(asked(), ""), own+"  ") - before; n != 1 {
			return fmt.Errorf("asked %d times", n)
		}
		return nil
	})
}

// TestAPrivateValueStaysHiddenInTheNextConversation shows neither its text nor gives it back to fill in.
func TestAPrivateValueStaysHiddenInTheNextConversation(t *testing.T) {
	a := fixture(t)
	private(a, "TARGET=private.example")
	client := a.Client
	a.sessionCommand("clear", "")
	forgets(a)

	if _, err := a.Variables.Validate("wraith::TARGET", true); err == nil {
		t.Fatal("the next conversation was given the value")
	}
	if got := a.Variables.Redact("see private.example"); got != "see wraith::TARGET" {
		t.Fatalf("the value of the last conversation is shown: %q", got)
	}

	private(a, "LATER=later.example")
	if got := client.Variables.Redact("later.example"); got != "wraith::LATER" {
		t.Fatalf("a client taken before shows a later value: %q", got)
	}
}

// TestACompactionSavesNoValueHiddenMeanwhile hides one while the memory is written and keeps the ids of commands.
func TestACompactionSavesNoValueHiddenMeanwhile(t *testing.T) {
	a := fixture(t)
	id := strings.Repeat("ab", 12)
	compacted := a.Session.Clone()
	compacted.RunReferences = []string{id}
	compacted.Summary, compacted.Facts = "works on private.example", []string{"tracked command id: " + id[:8], "host private.example"}
	private(a, "TARGET=private.example")
	private(a, "SHORT=ab")
	a.busy, a.compacting = true, true

	a.finishCompact(compactMsg{owner: a.conversation, Session: compacted, Archive: "original"})
	saved, err := a.Store.Load(a.Session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Summary != "works on wraith::TARGET" || saved.Facts[0] != "tracked command id: "+id[:8] || saved.Facts[1] != "host wraith::TARGET" {
		t.Fatalf("%q %q", saved.Summary, saved.Facts)
	}
}
