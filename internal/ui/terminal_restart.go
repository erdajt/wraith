package ui

import (
	"errors"
	"io"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/terminal"
)

// terminalExited leaves an ended shell on screen saying so; the extension that opened it decides what follows.
func (a *App) terminalExited(m terminalMsg) tea.Cmd {
	p := a.shells[m.ID]
	p.Err, p.Exited = "shell exited", true
	if m.Event.Err != nil && !errors.Is(m.Event.Err, io.EOF) {
		p.Err, p.Exited = "shell stopped: "+m.Event.Err.Error(), false
	}
	if p.Paste != nil {
		return a.answerPaste(p, "failed", "the shell ended")
	}
	if p.PasteID != "" {
		p.PasteID, p.PasteCancelled = "", false
		a.notice = "shell ended before it acknowledged the insertion · saved command retained"
	}
	return nil
}

// restartShell replaces a terminal buffer's shell and keeps the buffer, its windows and a staged command.
func (a *App) restartShell(id string) tea.Cmd {
	p := a.shells[id]
	if p == nil {
		a.notice = "that terminal is no longer open"
		return nil
	}
	failed := a.answerPaste(p, "failed", "the shell was restarted")
	if p.PTY != nil {
		p.PTY.Close()
	}
	width, height := p.Screen.Width, p.Screen.Height
	next := &pane{Owner: p.Owner, Name: p.Name, Spec: p.Spec, Restarts: p.Restarts + 1, Pending: p.Pending, Path: p.Path, Language: p.Language}
	next.Screen = terminal.NewScreen(width, height, a.scrollback(p.Spec))
	a.shells[id] = next
	cmd := tea.Batch(failed, a.launch(id, next))
	if next.Pending != "" && next.Err == "" {
		a.notice = "shell restarted · saved command retained for manual insertion"
		return cmd
	}
	return tea.Batch(cmd, a.takeSnippet(id))
}
