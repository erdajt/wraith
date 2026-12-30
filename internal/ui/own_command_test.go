package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/erdajt/wraith/internal/editor"
)

// TestABlockTheUserRunsStartsAtOnce and is saved. the assistant is given the output and goes on with it where a gate or
// the mode says so; anywhere else the user watches it, and is told how it ended.
func TestABlockTheUserRunsStartsAtOnce(t *testing.T) {
	const gate = `wraith.gates.add("ask", function(ctx) wraith.invocation.finish(ctx.invocation.id, { decision = "allow" }) end, `
	for name, c := range map[string]struct {
		mode, source string
		shared       bool
	}{
		"manual":             {mode: "manual", shared: true},
		"blocks":             {mode: "blocks"},
		"no gate":            {},
		"gate that shares":   {source: gate + `{ shares = true })`, shared: true},
		"gate that does not": {source: gate + `{ attended = true })`},
	} {
		t.Run(name, func(t *testing.T) {
			a := pluginFixture(t, c.source)
			if a.Config.Execution.Mode = c.mode; c.mode == "" {
				a.gates = nil
			}
			a.environmentCommand("set TARGET=private.example", false)
			a.popup = nil
			sent := modelCalls(a, func(string) string { return "observed" })
			a.selectedBlock = editor.Block{Language: "sh", Text: "printf 'at %s' wraith::TARGET; exit 3"}
			a.blockAction("run")
			if len(a.jobs.Snapshot()) != 1 || a.busy || a.proposal != nil || (a.popup == nil) != c.shared {
				t.Fatalf("%d jobs, busy %v, %+v: %q", len(a.jobs.Snapshot()), a.busy, a.popup, a.notice)
			}
			id := a.jobs.Snapshot()[0].Record.ID
			finishJobs(t, a)

			if record, err := a.history().Load(id); err != nil || record.Output != "at private.example" || record.ExitCode != 3 {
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
	a.runOwn("printf mine", "block")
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

// TestAStagedCommandRunsOnRequest without another question, and one that cannot start leaves nothing behind.
func TestAStagedCommandRunsOnRequest(t *testing.T) {
	a := askingApp(t)
	marker := filepath.Join(t.TempDir(), "ran")
	_, p := liveShell(t, a, "scratch")
	p.Pending = "touch " + editor.Quote(marker)
	a.Config.Execution.CommandTimeout = "soon"
	a.terminalKey(key("r"))
	if len(a.jobs.Snapshot()) != 0 || !strings.Contains(a.notice, "cannot run") {
		t.Fatalf("%q", a.notice)
	}
	a.Config.Execution.CommandTimeout = "10s"
	a.terminalKey(key("r"))
	if a.popup != nil || a.proposal != nil || len(a.jobs.Snapshot()) != 1 {
		t.Fatalf("%+v %q", a.popup, a.notice)
	}
	finishJobs(t, a)
	if _, err := os.Stat(marker); err != nil {
		t.Fatal(err)
	}
}

// TestCommandsOfTheUserStartWhileTheAssistantWrites and wait only for files that are being saved or restored.
func TestCommandsOfTheUserStartWhileTheAssistantWrites(t *testing.T) {
	a := askingApp(t)
	a.busy = true
	a.runOwn("printf now", "block")
	if len(a.jobs.Snapshot()) != 1 || !a.busy {
		t.Fatalf("%d jobs, %q", len(a.jobs.Snapshot()), a.notice)
	}
	a.busy = false
	finishJobs(t, a)

	a.historyWork = &historyOperation{}
	a.runOwn("printf one", "block")
	a.runOwn("printf two", "block")
	if a.settleDeferred(); len(a.jobs.Snapshot()) != 0 {
		t.Fatal("a command started beside a restore")
	}
	a.historyWork = nil
	if a.settleDeferred(); len(a.jobs.Snapshot()) != 2 {
		t.Fatalf("%d jobs, %q", len(a.jobs.Snapshot()), a.notice)
	}
	finishJobs(t, a)
}
