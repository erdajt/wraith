package ui

import (
	"cmp"
	"slices"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// inputLive reports whether the user is in the middle of input that a dialog opening now would capture.
// a draft, a command line, a selection, a key sequence, an open menu, a shell pane and a plugin surface all count,
// and so does any key pressed within the last second. it is about the user, so it reads the conversation on screen.
func (a *App) inputLive() bool {
	return a.inputOpen() || a.focusedSurfaceView() != nil || a.loading || a.Prompt.String() != "" || time.Since(a.lastKey) < time.Second
}

// inputOpen reports whether something of the host's besides the draft would receive the user's next key.
func (a *App) inputOpen() bool {
	if a.mouseSelection != nil || a.mousePress != nil && !a.mousePress.canceled {
		return true
	}
	if a.shown.inspection != nil || a.shown.popup != nil || a.lent != nil || a.pluginDialog != nil || a.editing {
		return true
	}
	if _, typing := a.typing(); typing || a.visualMode != "" || len(a.keyPending) > 0 {
		return true
	}
	return a.chatCount != "" || a.chatG || a.chatZ || a.chatMotionPending != ""
}

// raise opens a question the assistant caused, or holds it while the user's input is live or it is off screen,
// where nobody could answer it. open runs before any dialog exists, so no key meant for something else answers it.
// a conversation holds one question at a time: its loop makes no model call while one waits, so no second arises.
func (a *App) raise(q *question) tea.Cmd {
	q.row = ""
	if a.historyWork != nil || !a.onScreen() || a.inputLive() {
		a.held = q
		return nil
	}
	a.held, a.wary = nil, false
	return q.open()
}

// wait leaves a question as a row of the conversation until the user opens it.
func (a *App) wait(q *question) tea.Cmd {
	a.held, a.notice = q, ""
	if a.Config.Tips {
		a.notice = "enter on its row or /pending decides"
	}
	return nil
}

// quiet reports a request that waits as a row of the conversation and opens only when the user asks.
func (c *conversation) quiet() bool {
	return c.held != nil && c.held.row != ""
}

// openHeld opens the held question of the conversation on screen once input is free, or at once when the user asks.
// an approval nobody asked to see opens on a choice that runs nothing, in case a key was already on its way.
func (a *App) openHeld(asked bool) tea.Cmd {
	if a.historyWork != nil && (!asked || a.historyWork.intent == nil) {
		return nil
	}
	if a.inspection != nil || a.held == nil || !a.onScreen() || a.busy || a.loading || a.editing || a.popup != nil || a.pluginDialog != nil {
		return nil
	}
	if !asked && (a.admission != nil || a.inputLive() || a.quiet()) {
		return nil
	}
	open := a.held.open
	a.held, a.wary = nil, !asked
	return open()
}

// openRow opens the request that waits as a row because the user asked for it there, and says why when it
// cannot open yet.
func (a *App) openRow() tea.Cmd {
	label := a.waiting()
	cmd := a.openHeld(true)
	if a.held != nil {
		a.notice = "the " + label + " opens after the current dialog or operation"
	}
	return cmd
}

// lend draws the longest waiting background dialog over the screen; its keys act on the conversation that asked.
func (a *App) lend(asked bool) tea.Cmd {
	if a.historyWork != nil || a.shown.inspection != nil || a.lent != nil || a.shown.popup != nil || a.pluginDialog != nil || a.editing || !asked && a.inputLive() {
		return nil
	}
	var next *conversation
	for _, c := range a.beside() {
		if c.held == nil && c.popup == nil || !asked && c.popup == nil && c.quiet() {
			continue
		}
		if next == nil || c.Session.Created.Before(next.Session.Created) || c.Session.Created.Equal(next.Session.Created) && c.Session.ID < next.Session.ID {
			next = c
		}
	}
	if next == nil {
		return nil
	}
	a.lent = next
	cmd := a.within(next, func() tea.Cmd {
		if a.held == nil {
			return nil
		}
		open := a.held.open
		a.held, a.wary = nil, !asked
		return open()
	})
	a.unlend()
	return cmd
}

// unlend gives the screen back once the lent conversation has no dialog left.
func (a *App) unlend() {
	if a.lent != nil && (a.lent.popup == nil || a.lent.ended) {
		a.lent = nil
	}
}

// unresolved says how the user settles work on file history that waits for them, and is empty when none does. no
// request goes on before that.
func (a *App) unresolved() string {
	switch work := a.historyWork; {
	case work == nil || work.phase != nil:
		return ""
	case work.command != nil || work.file != nil:
		return historyUnsaved
	}
	return historyUnresolved
}

// blocked names the call of a conversation that waits for file history to be settled.
func (a *App) blocked(c *conversation) string {
	if call := c.taken(); call != nil && a.unresolved() != "" {
		return "call to " + call.Name
	}
	return ""
}

// waiting names the first question or request that waits for the user, on screen or beside it.
func (a *App) waiting() string {
	if a.shown.held != nil {
		return a.shown.held.label
	}
	if call := a.blocked(a.shown); call != "" {
		return call
	}
	label := ""
	for _, c := range a.beside() {
		asks := "request"
		if c.held != nil {
			asks = c.held.label
		} else if call := a.blocked(c); call != "" {
			asks = call
		} else if c.popup == nil || c == a.lent {
			continue
		}
		if name := a.named(c) + " · " + asks; label == "" || name < label {
			label = name
		}
	}
	return label
}

// dropHeld forgets a held question together with the work it belonged to.
func (a *App) dropHeld() {
	a.held = nil
}

// cautious moves an approval nobody asked to see onto a choice that runs nothing.
func (a *App) cautious() {
	if a.wary && a.popup != nil {
		a.popup.Index = max(0, slices.IndexFunc(a.popup.Items, func(i item) bool { return i.Value == cmp.Or(a.popup.Asks.safe, "view") }))
	}
	a.wary = false
}
