package ui

import tea "github.com/charmbracelet/bubbletea"

// scrollConversation changes only the native pane beneath the pointer.
func (a *App) scrollConversation(m tea.MouseMsg) {
	steps := a.Config.Appearance.MouseScrollLines
	if m.Button == tea.MouseButtonWheelUp {
		steps = -steps
	}
	places := a.windowPlaces()
	for i := len(places) - 1; i >= 0; i-- {
		place := places[i]
		if m.X < place.x || m.X >= place.x+place.width || m.Y < place.y || m.Y >= place.y+place.height {
			continue
		}
		view := a.windows[place.id]
		if view.surface != nil {
			return
		}

		rows := a.windowTranscript(view, max(10, place.width-5), a.cursorIn(place.id))
		if len(rows) == 0 {
			return
		}
		start := view.viewportStart(place.height)
		end := max(0, len(rows)-place.height)
		view.offset = max(0, min(start+steps, end))
		if view.chatCursor >= 0 {
			cursor := max(view.offset, min(view.chatCursor, view.offset+place.height-1, len(rows)-1))
			if cursor != view.chatCursor {
				view.chatCursor, view.selected = cursor, rows[cursor].Message
			}
		}
		view.jumpHold = view.offset < end
		view.follow = !view.jumpHold && view.visualMode == ""
		if view.follow {
			view.unseen = false
		}
		return
	}
}
