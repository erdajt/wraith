package ui

import (
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// inputLive reports whether the user is in the middle of input that a dialog opening now would capture.
// a draft, a command line, a selection, a key sequence, an open menu, a shell pane and a plugin surface all count,
// and so does any key pressed within the last second.
func (a *App) inputLive() bool {
	if a.popup != nil || a.pluginDialog != nil || a.editing {
		return true
	}
	if a.Prompt.String() != "" || a.commandMode || a.searchMode || a.visualMode != "" || len(a.keyPending) > 0 {
		return true
	}
	if strings.HasPrefix(a.focus, "terminal") || a.focusedSurfaceView() != nil {
		return true
	}
	return time.Since(a.lastKey) < time.Second
}

// raise opens a request the assistant caused, or holds it while the user's input is live.
// open runs before any dialog of the request exists, so nothing of it can be answered by a key meant for something else.
// one request is held at a time: the loop makes no model call while one waits, so no second can arise.
func (a *App) raise(label string, open func() tea.Cmd) tea.Cmd {
	if a.inputLive() {
		a.held, a.heldLabel = open, label
		return nil
	}
	a.held, a.heldLabel = nil, ""
	return open()
}

// openHeld opens the held request once input is free, or at once when the user asks for it.
func (a *App) openHeld(asked bool) tea.Cmd {
	if a.held == nil || a.busy || a.loading || a.editing || a.popup != nil || a.pluginDialog != nil {
		return nil
	}
	if !asked && a.inputLive() {
		return nil
	}
	open := a.held
	a.held, a.heldLabel = nil, ""
	return open()
}

// dropHeld forgets a held request together with the work it belonged to.
func (a *App) dropHeld() {
	a.held, a.heldLabel = nil, ""
}

// approveProposal opens the approval of the pending request, if it still exists.
func (a *App) approveProposal() tea.Cmd {
	if a.proposal == nil {
		return nil
	}
	return a.approve(*a.proposal)
}
