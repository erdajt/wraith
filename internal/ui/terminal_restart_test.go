package ui

import (
	"testing"
	"time"
)

// TestAShellThatEndedIsRestartedInItsBuffer leaves an ended shell saying so until an extension restarts it in place.
func TestAShellThatEndedIsRestartedInItsBuffer(t *testing.T) {
	a := fixture(t)
	a.Config.Shell = []string{"/bin/sh", "-i"}
	id, p := liveShell(t, a, "side")
	old := p.PTY
	p.Pending, p.Path = "printf kept", "/tmp/kept.sh"
	if err := old.Write([]byte("exit\n")); err != nil {
		t.Fatal(err)
	}
	deadline := time.After(3 * time.Second)
	for !p.Exited {
		select {
		case event, ok := <-old.Events:
			a.Update(terminalMsg{ID: id, PTY: old, Event: event, Open: ok})
		case <-deadline:
			t.Fatal("shell did not exit")
		}
	}
	if items := a.terminalItems(); len(items) != 1 || items[0].(map[string]any)["running"] != false || items[0].(map[string]any)["exited"] != true {
		t.Fatalf("an extension is not told the shell ended: %+v", items)
	}
	a.restartShell(id)
	next := a.shells[id]
	t.Cleanup(next.PTY.Close)
	if next.PTY == nil || next.PTY == old || next.Err != "" || next.Restarts != 1 || next.Pending != "printf kept" || !a.shellFocused() {
		t.Fatalf("the restarted shell lost its place or its staged command: %+v %q", next, a.notice)
	}
}
