package ui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/runner"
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
