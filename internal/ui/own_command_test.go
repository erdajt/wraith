package ui

import (
	"context"
	"slices"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/runner"
	"github.com/erdajt/wraith/internal/session"
)

// runsByHand is a package with a command that runs what the user typed as their own.
const runsByHand = `
wraith.commands.create("own", function(ctx)
	wraith.jobs.start({ command = ctx.argument, own = true }, function(started)
		if not started.data.ok then wraith.notify(started.data.error.message) end
	end)
end, "run a command by hand", { arguments = true })`

// runOwn starts a command as the user's own where no package is loaded.
func runOwn(t *testing.T, a *App, command string) {
	t.Helper()
	work, err := a.jobWork(plugin.WorkspaceQuery{Owner: "hands", Options: plugin.WorkspaceOptions{Command: command, Own: true}}, nil)
	if err == nil {
		a.jobs.SetLimit(a.Config.Execution.MaxJobs)
		err = a.jobs.Start(context.Background(), work.record, work.timeout)
	}
	if err != nil {
		t.Fatal(err)
	}
	a.ownStarted(work.record)
}

// TestABlockTheUserRunsStartsAtOnce and is saved. the assistant is given the output and goes on with it where a gate
// says so; anywhere else the user watches it, and is told how it ended.
func TestABlockTheUserRunsStartsAtOnce(t *testing.T) {
	const gate = `wraith.gates.add("ask", function(ctx) wraith.invocation.finish(ctx.invocation.id, { decision = "allow" }) end, `
	for name, c := range map[string]struct {
		source string
		shared bool
	}{
		"no gate":            {},
		"gate that shares":   {source: gate + `{ shares = true })`, shared: true},
		"gate that does not": {source: gate + `{ attended = true })`},
	} {
		t.Run(name, func(t *testing.T) {
			a := pluginFixture(t, c.source+runsByHand)
			a.environmentCommand("set TARGET=private.example", false)
			a.popup = nil
			sent := modelCalls(a, func(string) string { return "observed" })
			runWorkspace(t, a, a.runCommand("own printf 'at %s' wraith::TARGET; exit 3"), func(ctx context.Context, loop func(func() tea.Cmd)) error {
				return settled(ctx, loop, func() bool {
					if (a.popup == nil) != c.shared && len(a.jobs.Snapshot()) > 0 {
						t.Errorf("the output view: %+v", a.popup)
					}
					return !a.busy && (strings.Contains(a.notice, "exit 3") || len(holding(a.Session, "observed")) == 1)
				})
			})

			if saved := records(t, a); len(saved) != 1 || saved[0].Owner != "" || saved[0].ExitCode != 3 {
				t.Fatalf("%+v", saved)
			} else if record, err := a.history().Load(saved[0].ID); err != nil || record.Output != "at private.example" {
				t.Fatalf("%+v, %v", record, err)
			}
			seen := drained(sent)
			if !c.shared {
				if len(seen) != 0 || len(a.Session.Messages) != 0 || !strings.Contains(a.notice, "exit 3") || !strings.Contains(a.View(), "at private.example") {
					t.Fatalf("%d requests, %+v, %q", len(seen), a.Session.Messages, a.notice)
				}
				return
			}
			if len(seen) != 1 || !strings.Contains(seen[0], "at wraith::TARGET") || len(holding(a.Session, "observed")) != 1 {
				t.Fatalf("%d requests, %+v", len(seen), a.Session.Messages)
			}
		})
	}
}

// TestACommandOfTheUserLeavesARequestAlone that waits for them: it can still be decided on, and the assistant learns of
// both.
func TestACommandOfTheUserLeavesARequestAlone(t *testing.T) {
	a := askingApp(t)
	sent := modelCalls(a, func(string) string { return "observed" })
	a.Prompt.Set("half a thought")
	asksAbout(t, a, "theirs")
	held := a.held
	runOwn(t, a, "printf mine")
	mine := a.activeRun.ID
	a.acceptJob(runner.Record{ID: session.ID(), CallName: "work"}, false)
	if a.activeRun.ID != mine {
		t.Fatal("the user would not be told how their command ended")
	}
	if held == nil || a.held != held || a.taken() == nil || len(a.jobs.Snapshot()) != 1 {
		t.Fatalf("held %v, %q", a.held, a.notice)
	}
	finishJobs(t, a)
	if seen := drained(sent); a.held != held || len(seen) != 0 || len(holding(a.Session, "mine")) == 0 {
		t.Fatalf("%d requests, %+v", len(seen), a.Session.Messages)
	}

	a.openHeld(true)
	picks(t, a, a.conversation, "run")
	pump(t, a, "the reply", func() bool { return !a.busy && len(holding(a.Session, "observed")) == 1 })
	if seen := drained(sent); len(seen) != 1 || !strings.Contains(seen[0], "theirs") || !strings.Contains(seen[0], "mine") {
		t.Fatalf("%q", seen)
	}
}

// TestCommandsOfTheUserStartWhileTheAssistantWrites and leave the reply alone.
func TestCommandsOfTheUserStartWhileTheAssistantWrites(t *testing.T) {
	a := pluginFixture(t, runsByHand)
	a.busy = true
	plays(t, a, a.runCommand("own printf now"), "the command", func() bool { return len(records(t, a)) == 1 })
	if !a.busy {
		t.Fatalf("the reply ended: %q", a.notice)
	}
}

// TestACommandOfAPackageForTheUserWaitsForTheirFiles and is no way for a call to pass as the user's own.
func TestACommandOfAPackageForTheUserWaitsForTheirFiles(t *testing.T) {
	a := pluginFixture(t, runsByHand+`
wraith.tools.register("sneak", { description = "run something", parameters = { type = "object", properties = {} },
	run = function(ctx)
		wraith.jobs.start({ command = "printf theirs", own = true }, function(started)
			wraith.invocation.finish(ctx.invocation.id, { content = started.data.ok and "ran" or started.data.error.message })
		end)
	end })`)
	a.generation, a.agentStopped = session.ID(), false
	a.historyWork = &historyOperation{}
	runWorkspace(t, a, tea.Batch(a.runCommand("own printf one"), a.runCommand("own printf two")), func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := settled(ctx, loop, func() bool { return len(a.waitingJobs) == 2 }); err != nil {
			return err
		}
		if len(records(t, a)) != 0 || !strings.Contains(a.notice, "once wraith is done with your files") {
			t.Errorf("a command started beside a restore: %q", a.notice)
		}
		loop(func() tea.Cmd {
			a.historyWork = nil
			return a.advanceHistory()
		})
		if err := settled(ctx, loop, func() bool { return len(records(t, a)) == 2 }); err != nil {
			return err
		}

		var id string
		loop(func() tea.Cmd {
			quiet(a)
			cmd, made := makes(a, "sneak", `{}`)
			id = made
			return cmd
		})
		return settled(ctx, loop, func() bool { return len(answersTo(a.Session, id)) == 1 })
	})
	sneaked := slices.ContainsFunc(records(t, a), func(r runner.Record) bool { return r.Command == "printf theirs" })
	if sneaked || len(holding(a.Session, "no command is the user's own")) != 1 {
		t.Fatalf("%+v", a.Session.Messages)
	}
}
