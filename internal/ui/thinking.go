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

// mouse routes a gesture to its owner before considering newly exposed content.
func (a *App) mouse(m tea.MouseMsg) tea.Cmd {
	if a.mousePress != nil {
		return a.finishMouseRow(m)
	}
	if m.Action == tea.MouseActionPress {
		a.mouseSelection = nil
	}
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
	if a.beginMouseRow(m) {
		return nil
	}

	places := a.windowPlaces()
	for i := len(places) - 1; i >= 0; i-- {
		place := places[i]
		if m.X < place.x || m.X >= place.x+place.width || m.Y < place.y || m.Y >= place.y+place.height {
			continue
		}
		if a.windows[place.id].surface != nil {
			a.focusWindow(place.id)
			a.surfaceMouse(place, m.X, m.Y)
			return nil
		}
		break
	}
	return nil
}
