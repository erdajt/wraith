package ui

import (
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

// messageIndex resolves a content address only against the shown conversation.
func (a *App) messageIndex(id string) (int, bool) {
	owner, rest, ok := strings.Cut(id, ":")
	if !ok || !a.onScreen() || owner != a.Session.ID {
		return 0, false
	}

	text, _, ok := strings.Cut(rest, ":")
	index, err := strconv.Atoi(text)
	if !ok || err != nil || index < 0 || index >= len(a.Session.Messages) {
		return 0, false
	}
	return index, id == workspaceMessageID(a.Session, index)
}

// jumpMessage validates the source before changing focus or viewport state.
func (a *App) jumpMessage(id string) tea.Cmd {
	index, ok := a.messageIndex(id)
	if !ok {
		a.notice = "message is no longer available in this conversation"
		return nil
	}

	var target *windowPlace
	for _, place := range a.windowPlaces() {
		if a.windows[place.id].surface == nil && (target == nil || place.id == a.windowID) {
			copy := place
			target = &copy
		}
	}
	if target == nil {
		a.notice = "open a conversation window to jump to this message"
		return nil
	}

	view := *a.windows[target.id]
	lines := a.windowTranscript(&view, max(10, target.width-5), true)
	if !view.selectMessageRow(lines, index) {
		a.notice = "message has no visible row"
		return nil
	}

	view.visualMode = ""
	*a.windows[target.id] = view
	a.focusWindow(target.id)
	a.revealCursor(len(lines))
	a.follow, a.jumpHold = false, true
	return nil
}
