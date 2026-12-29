package ui

import (
	"fmt"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/terminal"
)

type pasteMsg struct {
	ID    string
	PTY   *terminal.PTY
	Event terminal.PasteEvent
	Open  bool
}

type pasteTimeoutMsg struct {
	Shell string
	PTY   *terminal.PTY
	ID    string
}

// insertSaved queues one saved snippet while retaining manual recovery until acknowledgement.
func (a *App) insertSaved(shell string) tea.Cmd {
	p := a.shells[shell]
	if p == nil || p.Pending == "" || p.PasteID != "" {
		return nil
	}
	id, err := p.PTY.QueuePaste(p.Pending)
	if err != nil {
		a.notice = err.Error() + " · enter inserts manually"
		return nil
	}
	p.PasteID, p.PasteCancelled = id, false
	a.notice = "waiting for an empty shell prompt · esc cancels insertion"
	pty := p.PTY
	return tea.Tick(pasteTime, func(time.Time) tea.Msg { return pasteTimeoutMsg{Shell: shell, PTY: pty, ID: id} })
}

// pasted applies acknowledgements only to the matching pane and saved payload.
func (a *App) pasted(m pasteMsg) tea.Cmd {
	p := a.shells[m.ID]
	if p == nil || p.PTY != m.PTY {
		return nil
	}
	if !m.Open {
		p.PTY.Pastes = nil
		if p.Paste != nil {
			p.PTY.CancelPaste(p.PasteID)
			return tea.Batch(a.answerPaste(p, "failed", "the shell can no longer say what became of the text"), a.readTerminal(m.ID))
		}
		if p.PasteID != "" {
			p.PTY.CancelPaste(p.PasteID)
			a.notice = "shell insertion outcome is unknown · restart the shell before reinserting; saved command retained"
		}
		return a.readTerminal(m.ID)
	}
	if m.Event.ID != p.PasteID {
		return a.readTerminal(m.ID)
	}
	if p.Paste != nil {
		return tea.Batch(a.answerPaste(p, m.Event.Status, ""), a.readTerminal(m.ID))
	}
	p.PasteID = ""
	switch m.Event.Status {
	case "inserted":
		p.Pending = ""
		a.notice = "command inserted into shell; review it, then press enter to execute"
		if p.PasteCancelled {
			a.notice = "command was inserted before cancellation · inspect the shell line before continuing"
		}
	case "occupied":
		a.notice = "shell input is occupied · saved command retained; clear the line before inserting"
	case "cancelled":
		a.notice = "automatic insertion cancelled · saved command retained"
	default:
		a.notice = fmt.Sprintf("shell insertion failed (%s) · saved command retained", m.Event.Status)
	}
	return a.readTerminal(m.ID)
}
