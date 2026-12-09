package ui

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/terminal"
)

func TestTerminalCopyModeSnapshotsSearchesAndYanks(t *testing.T) {
	a := fixture(t)
	a.Config.Clipboard = nil
	s := terminal.NewScreen(40, 4, 50)
	s.Feed([]byte("first\r\ncall(a, bee)\r\nlast"))
	a.panes[1] = &pane{Screen: s}
	if handled, _ := a.terminalReaderKey(1, tea.KeyMsg{Type: tea.KeyEsc}); handled || a.panes[1].Reader != nil {
		t.Fatal("the first escape did not reach the shell")
	}
	a.terminalReaderKey(1, tea.KeyMsg{Type: tea.KeyEsc})
	r := a.panes[1].Reader
	if r == nil {
		t.Fatal("escape pressed twice did not enter normal mode")
	}
	for _, named := range []tea.KeyType{tea.KeyUp, tea.KeyLeft, tea.KeyDown, tea.KeyRight, tea.KeyHome, tea.KeyEnd} {
		a.terminalReaderKey(1, tea.KeyMsg{Type: named})
	}
	if r.Buffer.String() != "first\ncall(a, bee)\nlast" {
		t.Fatalf("a named key was typed into the snapshot: %q", r.Buffer.String())
	}

	a.terminalReaderKey(1, key("/call"))
	a.terminalReaderKey(1, tea.KeyMsg{Type: tea.KeyEnter})
	a.terminalReaderKey(1, key("yf,"))

	if string(a.Prompt.Register) != "call(a," {
		t.Fatalf("copied %q", a.Prompt.Register)
	}

	s.Feed([]byte(" changed"))

	if r.Buffer.String() != "first\ncall(a, bee)\nlast" {
		t.Fatal("live output changed snapshot")
	}

	a.terminalReaderKey(1, key("i"))

	if a.panes[1].Reader != nil {
		t.Fatal("copy mode did not exit")
	}
}
