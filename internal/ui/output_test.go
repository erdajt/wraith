package ui

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/runner"
)

// TestAnOutputOpensByItsJob opens one job's output without the list: to read, and to follow.
func TestAnOutputOpensByItsJob(t *testing.T) {
	a := fixture(t)
	id := launched(t, a, runner.Record{Session: a.Session.ID, Command: "printf first; sleep 30", Title: "scan the lab"})
	drain(t, a)
	a.popup = nil
	if a.runCommand("history " + id[:8]); a.popup == nil || a.popup.Kind != "run-output" || a.popup.Record.ID != id || a.popup.Reader.Follow {
		t.Fatalf("the output did not open by the start of its id: %q", a.notice)
	}
	a.popup = nil
	if a.runCommand("history " + id + " follow"); a.popup == nil || !a.popup.Reader.Follow || a.popup.Reader.Buffer.Pos != len(a.popup.Reader.Buffer.Text)-1 {
		t.Fatalf("the output is not followed from its end: %q", a.notice)
	}
	if a.readerKey(tea.KeyMsg{Type: tea.KeyCtrlT}); a.popup.Reader.Follow {
		t.Fatal("the key that follows did not end the following")
	}
	a.readerKey(key("g"))
	a.readerKey(key("g"))
	if a.readerKey(key("e")); a.popup.Reader.Follow || a.editing || a.popup.Reader.Buffer.Pos == 0 {
		t.Fatalf("e is not the reader's own motion: at %d", a.popup.Reader.Buffer.Pos)
	}
	a.readerKey(key("g"))
	a.readerKey(key("g"))
	start := a.popup.Reader.Buffer.Pos
	a.readerKey(key("f"))
	a.readerKey(key("r"))
	if b := a.popup.Reader.Buffer; a.popup.Reader.Follow || b.Pos <= start || b.Text[b.Pos] != 'r' {
		t.Fatalf("f did not find the letter it was given: at %d from %d", b.Pos, start)
	}
	a.popup = nil
	if a.runCommand("history 000000"); a.popup != nil || a.notice != "no job 000000" {
		t.Fatalf("a job nobody started was opened: %q", a.notice)
	}
	a.cancelJob(id)
	finishJobs(t, a)
}
