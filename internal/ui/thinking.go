package ui

import (
	"fmt"

	tea "github.com/charmbracelet/bubbletea"
)

// thinkingKey identifies per-message thinking expansion state within a session.
func (a *App) thinkingKey(index int) string { return fmt.Sprintf("%s:%d", a.Session.ID, index) }

// thinkingOpen resolves a message's expansion override or the default thinking visibility.
func (a *App) thinkingOpen(index int) bool {
	if expanded, ok := a.thinkingExpanded[a.thinkingKey(index)]; ok {
		return expanded
	}
	return a.showThinking
}

// toggleThinking toggles thinking for a message and keeps its heading in view.
// on a notice it folds or unfolds the row's detail where it stands.
func (a *App) toggleThinking(index int) {
	if index >= 0 && index < len(a.Session.Messages) && a.Session.Messages[index].Notice() {
		if a.thinkingExpanded == nil {
			a.thinkingExpanded = map[string]bool{}
		}
		a.thinkingExpanded["row:"+a.thinkingKey(index)] = !a.activityOpen(index)
		return
	}
	lines := a.transcript(a.chatWidth())
	for n, line := range lines {
		if line.Message == index && line.Thinking {
			if a.thinkingExpanded == nil {
				a.thinkingExpanded = map[string]bool{}
			}
			a.thinkingExpanded[a.thinkingKey(index)] = !a.thinkingOpen(index)
			a.offset = max(0, n-1)
			a.follow = false
			return
		}
	}
	a.notice = "selected response has no thinking output"
}

// mouse toggles a clicked thinking heading when no popup or terminal covers it.
func (a *App) mouse(m tea.MouseMsg) tea.Cmd {
	if a.regionPress != nil {
		return a.finishRegionPress(m)
	}

	if preview := a.previewMenu(); a.Config.Appearance.Mouse && preview != nil {
		for _, action := range preview.Preview.actions {
			if m.Action == tea.MouseActionPress && m.Button == tea.MouseButtonLeft &&
				action.width == a.width && action.height == a.height && m.Y == a.height-1 && m.X >= action.start && m.X < action.end {
				return a.decideDraft(preview, action.ref, action.reason)
			}
		}
		switch m.Button {
		case tea.MouseButtonWheelUp:
			return a.previewKey(preview, tea.KeyMsg{Type: tea.KeyUp})
		case tea.MouseButtonWheelDown:
			return a.previewKey(preview, tea.KeyMsg{Type: tea.KeyDown})
		}
		return nil
	}

	if a.beginRegionPress(m) {
		return nil
	}

	if a.promptMouse(m) {
		return nil
	}

	body := a.geometry().body
	if !a.Config.Appearance.Mouse || a.popup != nil || a.lent != nil || a.pluginDialog != nil {
		return nil
	}

	outside := m.X < body.x || m.X >= body.x+body.width || m.Y < body.y || m.Y >= body.y+body.height
	if outside && !a.screenRectCovered(windowRect{m.X, m.Y, 1, 1}) {
		return nil
	}

	if m.Button == tea.MouseButtonWheelUp || m.Button == tea.MouseButtonWheelDown {
		if a.regionInputAvailable() {
			a.scrollConversation(m)
		}
		return nil
	}

	if m.Action != tea.MouseActionPress || m.Button != tea.MouseButtonLeft {
		return nil
	}

	places := a.windowPlaces()
	for i := len(places) - 1; i >= 0; i-- {
		place := places[i]
		if m.X < place.x || m.X >= place.x+place.width || m.Y < place.y || m.Y >= place.y+place.height {
			continue
		}
		if label, x, y := a.unseenMark(place); label != "" && m.Y == y && m.X >= x {
			a.toEnd(place.id)
			break
		}
		view := a.windows[place.id]
		index := view.offset + m.Y - place.y
		if view.surface == nil && index >= 0 && index < len(view.rows) && view.rows[index].Draft.attempt != nil {
			ref := view.rows[index].Draft
			a.focusWindow(place.id)
			a.openDraft(ref)
			return nil
		}
		a.focusWindow(place.id)
		if a.windows[place.id].surface != nil {
			a.surfaceMouse(place, m.X, m.Y)
			return nil
		}
		lines := a.transcript(a.chatWidth())
		start := a.viewportStart(place.height)
		index = start + m.Y - place.y
		if index < len(lines) {
			a.chatCursor, a.chatColumn = index, max(0, m.X-place.x-2)
			a.selected = lines[index].Message
			a.revealCursor(len(lines))
			if lines[index].Thinking {
				a.toggleThinking(a.selected)
			}
			if lines[index].Section == "waiting" {
				return a.openRow()
			}
		}
		break
	}
	return nil
}
