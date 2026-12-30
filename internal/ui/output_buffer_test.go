package ui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/runner"
	"github.com/erdajt/wraith/internal/session"
)

// viewer is a package that shows the output of a job under a line of its own.
const viewer = `
package.preload.viewer = function() return { setup = function()
 local buffer, window
 wraith.commands.create("view", function(ctx)
  buffer = wraith.buffers.create({ name = "output", job = ctx.argument, lines = { "$ the command" } })
  window = wraith.windows.open(buffer, { kind = "float", position = "center", width = 60, height = 8, focus = true, follow = true })
  wraith.buffers.set_keymap(buffer, "buffer.normal", "q", function() wraith.windows.close(window) end, "close")
 end, "view a job", { arguments = true })
 wraith.commands.create("copy", function(ctx)
  wraith.editor.open({ buffer = buffer }, function(done)
   wraith.notify("the editor closed: " .. tostring(done.data.ok) .. tostring(done.data.ok and next(done.data.result)))
  end)
 end, "open the output in the editor")
 wraith.commands.create("share", function(ctx)
  wraith.jobs.share({ id = ctx.argument }, function(done)
   wraith.notify(done.data.ok and done.data.result.status or done.data.error.code)
  end)
 end, "share a job", { arguments = true })
 wraith.commands.create("again", function()
  wraith.windows.configure(window, { follow = true, title = "followed again" })
 end, "follow again")
 wraith.commands.create("head", function() wraith.buffers.set_lines(buffer, 0, -1, { "$ the command", "ended" }) end, "change the head")
end } end
wraith.plugins.load("viewer")`

// TestABufferShowsTheOutputOfAJob while it runs and after it, stands still where the user reads or selects, and goes
// back to following when its package says so. nothing of the output is in what the package can read.
func TestABufferShowsTheOutputOfAJob(t *testing.T) {
	a := pluginFixture(t, viewer)
	a.width, a.height, a.Config.Animations = 100, 30, true
	more := filepath.Join(t.TempDir(), "more")
	id := launched(t, a, runner.Record{Session: a.Session.ID, Command: "seq 1 40; until [ -e " + more + " ]; do sleep 0.01; done; seq 41 80; sleep 30"})
	text := func() string {
		if view := a.focusedSurfaceView(); view != nil {
			return view.reader.Buffer.String()
		}
		return ""
	}
	at := func() string {
		b := a.focusedSurfaceView().reader.Buffer
		line, _, _ := strings.Cut(string(b.Text[strings.LastIndex(string(b.Text[:b.Pos]), "\n")+1:]), "\n")
		return line
	}
	runWorkspace(t, a, a.runCommand("view "+id), func(ctx context.Context, loop func(func() tea.Cmd)) error {
		wait := func(done func() bool) {
			t.Helper()
			if err := settled(ctx, loop, done); err != nil {
				t.Errorf("%v: %q %q %q", err, text()[max(0, len(text())-12):]+" at "+at(), a.focusedSurfaceView().window.Title, a.notice)
			}
		}
		press := func(keys ...string) {
			for _, k := range keys {
				loop(func() tea.Cmd { return a.key(key(k)) })
			}
		}
		wait(func() bool { return strings.HasSuffix(text(), "\n39\n40\n") })
		loop(func() tea.Cmd {
			if screen := ansi.Strip(a.View()); !strings.HasPrefix(text(), "$ the command\n1\n2\n") || !strings.Contains(screen, "│40 ") || a.inputMode() != "buffer.normal" {
				t.Errorf("%s in %s", screen, a.inputMode())
			}
			return nil
		})
		press("g", "g", "V", "j")
		loop(func() tea.Cmd { return tea.Batch(func() tea.Msg { return os.WriteFile(more, nil, 0o600) }) })
		time.Sleep(2 * outputPace)
		wait(func() bool {
			return strings.HasSuffix(text(), "\n40\n") && a.focusedSurfaceView().window.Follow == false
		})
		loop(func() tea.Cmd { return a.key(tea.KeyMsg{Type: tea.KeyEsc}) })
		wait(func() bool { return strings.HasSuffix(text(), "\n80\n") && at() == "1" })
		loop(func() tea.Cmd { return a.runCommand("again") })
		wait(func() bool { return a.focusedSurfaceView().window.Title == "followed again" && at() == "80" })
		loop(func() tea.Cmd { a.cancelJob(id); return a.runCommand("head") })
		wait(func() bool {
			return strings.HasPrefix(text(), "$ the command\nended\n1\n") && len(a.jobs.Snapshot()) == 0
		})
		loop(func() tea.Cmd {
			view := a.focusedSurfaceView()
			if buffer, err := a.plugins.Surfaces().Buffer(view.window.BufferID); err != nil || len(buffer.Lines) != 2 {
				t.Errorf("the package can read %q, %v", buffer.Lines, err)
			}
			return a.key(key("q"))
		})
		wait(func() bool { return a.focusedSurfaceView() == nil })
		loop(func() tea.Cmd { return a.runCommand("view " + id) })
		wait(func() bool { return strings.HasSuffix(text(), "\n80\n") })
		loop(func() tea.Cmd { return a.runCommand("view 000000000000000000000000") })
		wait(func() bool {
			return strings.HasSuffix(text(), "\nthe output could not be read: no such file or directory")
		})
		loop(func() tea.Cmd {
			return func() tea.Msg {
				return a.history().Save(runner.Record{ID: strings.Repeat("0", 24), Output: "late", Finished: time.Now()})
			}
		})
		wait(func() bool { return strings.HasSuffix(text(), "\nlate") })
		loop(func() tea.Cmd {
			a.outputs[a.focusedSurfaceView().window.BufferID].state = ""
			return func() tea.Msg { return os.Remove(filepath.Join(a.history().Root, strings.Repeat("0", 24)+".json.gz")) }
		})
		wait(func() bool {
			return strings.HasSuffix(text(), "the output could not be read: no such file or directory") && !strings.Contains(text(), "late")
		})
		loop(func() tea.Cmd {
			return func() tea.Msg {
				return a.history().Save(runner.Record{ID: strings.Repeat("0", 24), Output: "late", Finished: time.Now()})
			}
		})
		wait(func() bool { return strings.HasSuffix(text(), "\nlate") && strings.Count(text(), "late") == 1 })
		loop(func() tea.Cmd {
			a.key(key("0"))
			before := a.pluginTarget()
			a.receiveOutput(jobOutputMsg{output: a.outputs[a.focusedSurfaceView().window.BufferID], state: "saved", text: "late and more", same: 4, kept: 4})
			if a.pluginTarget() == before {
				t.Error("a callback cannot tell that the text it looked at has changed")
			}
			return nil
		})
		return nil
	})
}

// TestTheNewestPartOfALongOutputIsShown from the start of a line on, or the end of a line that is as long, with a note.
func TestTheNewestPartOfALongOutputIsShown(t *testing.T) {
	const note = "[the output before this line is not shown here]\n"
	lines := strings.Repeat("0123456789abcde\n", outputBytes/16+10) + "end"
	got, kept := newestOutput(runner.Record{Output: lines, Finished: time.Now()}, int64(len(lines)-3), "none of it")
	if !strings.HasPrefix(got, note+"0123456789abcde\n") || got[kept:] != "end" || len(got) > outputBytes+64 {
		t.Errorf("%d bytes from %q, new are %q", len(got), got[:80], got[kept:min(len(got), kept+80)])
	}
	got, _ = newestOutput(runner.Record{Output: "é" + strings.Repeat("é", outputBytes/2) + "\n", Finished: time.Now()}, 0, "")
	if !strings.HasPrefix(got, note+"éé") || !strings.HasSuffix(got, "éé\n") || len(got) < outputBytes/2 {
		t.Errorf("%d bytes from %q of one line", len(got), got[:min(len(got), 80)])
	}
}

// TestALongOutputStaysWhereItIsRead although the start of what wraith keeps of it moves on, and keeps a selection when
// the job ends.
func TestALongOutputStaysWhereItIsRead(t *testing.T) {
	for name, limit := range map[string]int{"all of it is kept": 0, "its middle is not kept": 64 << 10} {
		t.Run(name, func(t *testing.T) { staysWhereItIsRead(t, limit) })
	}
}

func staysWhereItIsRead(t *testing.T, limit int) {
	a := pluginFixture(t, viewer)
	a.width, a.height = 100, 30
	folder := t.TempDir()
	more, last := filepath.Join(folder, "more"), filepath.Join(folder, "last")
	id := launched(t, a, runner.Record{Session: a.Session.ID, CaptureLimit: limit, Command: "seq 1 30000; until [ -e " + more + " ]; do sleep 0.01; done; seq 30001 30500; until [ -e " + last + " ]; do sleep 0.01; done; seq 30501 31000"})
	line := func() string {
		b := a.focusedSurfaceView().reader.Buffer
		start := strings.LastIndex(string(b.Text[:b.Pos]), "\n") + 1
		text, _, _ := strings.Cut(string(b.Text[start:]), "\n")
		return text
	}
	row := func() int {
		a.View()
		r := a.focusedSurfaceView().reader
		return strings.Count(string(r.Buffer.Text[:r.Buffer.Pos]), "\n") - r.Offset
	}
	runWorkspace(t, a, a.runCommand("view "+id), func(ctx context.Context, loop func(func() tea.Cmd)) error {
		p := pressing{t, a, ctx, loop}
		p.wait("the tail", func() bool {
			text := readerText(a)
			return strings.HasPrefix(text, "$ the command\n1\n2\n") && strings.Contains(text, " bytes are not kept here") == (limit > 0) && strings.HasSuffix(text, "\n30000\n")
		})
		p.keys("k", "k", "k", "k", "k")
		p.wait("a line above the end", func() bool { return line() == "29995" })
		stood := 0
		p.loop(func() tea.Cmd {
			stood = row()
			return tea.Batch(func() tea.Msg { return os.WriteFile(more, nil, 0o600) })
		})
		p.wait("more of it", func() bool { return strings.HasSuffix(readerText(a), "\n30500\n") })
		p.loop(func() tea.Cmd {
			if line() != "29995" || row() != stood {
				t.Errorf("the cursor went to %q, row %d of %d", line(), row(), stood)
			}
			return nil
		})

		p.keys("V", "j")
		p.loop(func() tea.Cmd { return tea.Batch(func() tea.Msg { return os.WriteFile(last, nil, 0o600) }) })
		p.wait("the end of the job", func() bool { return len(a.jobs.Snapshot()) == 0 })
		p.run("head")
		p.wait("the new head", func() bool { return strings.HasPrefix(readerText(a), "$ the command\nended\n") })
		time.Sleep(2 * outputPace)
		p.loop(func() tea.Cmd {
			if b := a.focusedSurfaceView().reader.Buffer; !strings.HasPrefix(b.Mode, "visual") || line() != "29996" || strings.HasSuffix(b.String(), "\n31000\n") {
				t.Errorf("the selection was lost: %s at %q", b.Mode, line())
			}
			return a.key(tea.KeyMsg{Type: tea.KeyEsc})
		})
		p.wait("all of it", func() bool {
			return strings.HasPrefix(readerText(a), "$ the command\nended\n1\n2\n") && strings.HasSuffix(readerText(a), "\n31000\n")
		})
		p.wait("the same line", func() bool { return line() == "29996" })
		return nil
	})
}

// TestACallReachesNoJobOfAnotherConversation although a package asks for all of them, and shares none.
func TestACallReachesNoJobOfAnotherConversation(t *testing.T) {
	a := pluginFixture(t, `
wraith.tools.register("look", { description = "look", inline = true, parameters = { type = "object", required = { "id" }, properties = { id = { type = "string" } } }, run = function(ctx)
 local id, said = ctx.data.arguments.id, {}
 local function say(text)
  said[#said + 1] = text
  if #said == 3 then
   table.sort(said)
   wraith.invocation.finish(ctx.invocation.id, table.concat(said, ", "))
  end
 end
 wraith.jobs.get({ id = id, all = true }, function(got) say("get " .. tostring(got.data.ok)) end)
 wraith.jobs.list({ all = true }, function(got) say("list " .. #got.data.result.page.items) end)
 wraith.jobs.share({ id = id }, function(got) say("share " .. (got.data.ok and "yes" or got.data.error.code)) end)
end })`)
	modelCalls(a, func(string) string { return "noted" })
	other := runner.Record{ID: session.ID(), Session: session.ID(), Directory: t.TempDir(), Command: "echo", Output: "elsewhere", Status: "completed", Finished: time.Now()}
	if err := a.history().Save(other); err != nil {
		t.Fatal(err)
	}
	runWorkspace(t, a, nil, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		text, _, err := asked(ctx, loop, a, "look", `{"id":"`+other.ID+`"}`)
		if !strings.Contains(text, "get false, list 0, share refused") {
			t.Errorf("%q", text)
		}
		return err
	})
}

// TestTheUserHandsAnOutputOnThroughAPackage to their editor, all of what was kept, and to the assistant, once.
func TestTheUserHandsAnOutputOnThroughAPackage(t *testing.T) {
	a := pluginFixture(t, viewer)
	a.width, a.height = 100, 30
	opened := filepath.Join(t.TempDir(), "opened")
	a.Config.Editor = []string{"sh", "-c", `cp "$1" "$0"; echo changed > "$1"`, opened}
	sent := modelCalls(a, func(string) string { return "noted" })
	record, err := a.history().Run(t.Context(), runner.Record{ID: session.ID(), Session: a.Session.ID, Directory: a.Directory, Shell: "/bin/sh", Command: "echo evidence"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	runWorkspace(t, a, a.runCommand("view "+record.ID), func(ctx context.Context, loop func(func() tea.Cmd)) error {
		for _, step := range []struct{ command, notice string }{
			{"copy", "the editor closed: truenil"}, {"share 000000000000000000000000", "not_found"}, {"share " + record.ID, "busy"}, {"share " + record.ID, ""}, {"share " + record.ID, "known"},
		} {
			loop(func() tea.Cmd {
				if a.historyWork = nil; step.notice == "busy" {
					a.historyWork = &historyOperation{}
				}
				return a.runCommand(step.command)
			})
			if err := settled(ctx, loop, func() bool {
				return a.notice == step.notice || step.notice == "" && len(sent) == 1 && turnOver(a)()
			}); err != nil {
				return fmt.Errorf("%s: %q: %w", step.command, a.notice, err)
			}
		}
		return nil
	}, strings.NewReader(""))
	if text, err := os.ReadFile(opened); err != nil || string(text) != "$ the command\nevidence\n" || len(edits(t, a)) != 0 {
		t.Errorf("the editor was given %q, %v", text, err)
	}
	if all := strings.Join(drained(sent), "\n"); len(a.Session.SharedRuns) != 1 || strings.Count(all, "evidence") == 0 || len(holding(a.Session, "evidence")) != 1 {
		t.Errorf("%v: %s", a.Session.SharedRuns, all)
	}
}

// TestAnOutputLeavesOutWhatIsNotWritten whole, and says how much of it was not kept.
func TestAnOutputLeavesOutWhatIsNotWritten(t *testing.T) {
	for want, record := range map[string]runner.Record{
		"caf":       {Output: "caf\xc3"},
		"café":      {Output: "caf\xc3\xa9"},
		"caf\ufffd": {Output: "caf\xc3", Finished: time.Now()},
		"0123456":   {Output: "0123", Truncated: true, Tail: "23456", TailOffset: 2},
		"01\n[3 bytes are not kept here; the end of the output follows]\n56": {Output: "01", Truncated: true, Tail: "56", TailOffset: 5},
	} {
		if got := outputText(record); got != want {
			t.Errorf("%q for %+v", got, record)
		}
	}
}

// TestAnOutputIsTheSameInTwoWindows whatever is written and however little of it is kept, also after a failed read.
func TestAnOutputIsTheSameInTwoWindows(t *testing.T) {
	a := pluginFixture(t, `
wraith.commands.create("two", function(ctx)
 local buffer = wraith.buffers.create({ name = "output", job = ctx.argument, lines = { "$ é" } })
 wraith.windows.open(buffer, { kind = "split", position = "right" })
 wraith.windows.open(buffer, { kind = "float", position = "center", width = 60, height = 8, focus = true })
end, "open two windows", { arguments = true })`)
	a.width, a.height = 120, 40
	applyPluginEvents(t, a, a.runCommand("two "+strings.Repeat("0", 24)))
	var views []*surfaceView
	for _, view := range a.windows {
		if view.surface != nil {
			views = append(views, view.surface)
		}
	}
	if len(views) != 2 {
		t.Fatalf("%d windows", len(views))
	}

	if n := shared("aé", "aè"); n != 1 {
		t.Errorf("%d bytes are shared", n)
	}
	buffer := a.surfaceBuffers[views[0].window.BufferID]
	output := &jobOutput{}
	a.outputs = map[string]*jobOutput{buffer.ID: output}
	written := ""
	for _, more := range []string{"é\n", "世", "\xc3", "\xa9", "", "éè", "éè", "\n", "界\n"} {
		written += more
		kept, last := written[:min(12, len(written))], written[max(0, len(written)-8):]
		record := runner.Record{Output: kept, Observed: int64(len(written)), Truncated: len(written) > len(kept), Tail: last, TailOffset: int64(len(written) - len(last))}
		text, from := newestOutput(record, output.seen, output.text)
		message := changed(output.text, text, from)
		if more == "" {
			text = "the output could not be read"
			message = changed(output.text, text, 0)
		}
		message.output, message.state, message.seen = output, written, record.Observed
		a.receiveOutput(message)
		for i, view := range views {
			if got := view.reader.Buffer.String(); got != "$ é\n"+text {
				t.Errorf("window %d after %q shows %q, not %q", i, more, got, text)
			}
		}
	}
}
