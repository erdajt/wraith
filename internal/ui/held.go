package ui

import (
	"slices"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// inputLive reports whether the user is in the middle of input that a dialog opening now would capture.
// a draft, a command line, a selection, a key sequence, an open menu, a shell pane and a plugin surface all count,
// and so does any key pressed within the last second. it is about the user, so it reads the conversation on screen.
func (a *App) inputLive() bool {
	if a.shown.popup != nil || a.pluginDialog != nil || a.editing || a.loading {
		return true
	}
	if a.Prompt.String() != "" || a.commandMode || a.searchMode || a.visualMode != "" || len(a.keyPending) > 0 {
		return true
	}
	if a.chatCount != "" || a.chatG || a.chatZ || a.chatMotionPending != "" {
		return true
	}
	if strings.HasPrefix(a.focus, "terminal") || a.focusedSurfaceView() != nil {
		return true
	}
	return time.Since(a.lastKey) < time.Second
}

// raise opens a question the assistant caused, or holds it while the user's input is live.
// open runs before any dialog of the question exists, so nothing of it can be answered by a key meant for something else.
// a conversation holds one question at a time: its loop makes no model call while one waits, so no second can arise.
// a conversation that is not on screen always holds, because its question can only be answered where the user can see it.
func (a *App) raise(label string, open func() tea.Cmd) tea.Cmd {
	if !a.onScreen() || a.inputLive() {
		a.held = &question{label, open}
		return nil
	}
	a.held, a.wary = nil, false
	return open()
}

// deciding reports whether a command request has its dialog or is about to get it.
// a request held for later is not a dialog: until it opens, every command and key stays the user's.
func (a *App) deciding() bool {
	return a.proposal != nil && a.held == nil
}

// openHeld opens the held question of the conversation on screen once input is free, or at once when the user asks.
func (a *App) openHeld(asked bool) tea.Cmd {
	if a.held == nil || !a.onScreen() || a.busy || a.loading || a.editing || a.popup != nil || a.pluginDialog != nil {
		return nil
	}
	if !asked && a.inputLive() {
		return nil
	}
	open := a.held.open
	// an approval nobody asked to see opens on a choice that runs nothing, in case a key was already on its way.
	a.held, a.wary = nil, !asked
	return open()
}

// dropHeld forgets a held question together with the work it belonged to.
func (a *App) dropHeld() {
	a.held = nil
}

// approveProposal opens the approval of the pending request, if it still exists.
func (a *App) approveProposal() tea.Cmd {
	request := a.proposal
	if request == nil {
		return nil
	}
	cmd := a.approve(*request)
	if a.proposal == request {
		// it could not be shown, so it could never be answered; the status line says why.
		a.proposal = nil
	}
	return cmd
}

// cautious moves an approval nobody asked to see onto its viewing choice.
func (a *App) cautious() {
	if a.wary && a.popup != nil {
		a.popup.Index = max(0, slices.IndexFunc(a.popup.Items, func(i item) bool { return i.Value == "view" }))
	}
	a.wary = false
}
