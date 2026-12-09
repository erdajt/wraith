package ui

// tail grows whenever the conversation on screen grows at its end.
func (a *App) tail() uint64 {
	return uint64(len(a.Session.Messages))<<32 | uint64(len(a.partial.Content)+len(a.partial.Thinking))
}

// cursorIn reports whether the user's cursor is in a conversation window.
func (a *App) cursorIn(id uint64) bool {
	return id == a.windowID && a.focus == "chat"
}

// settleViews decides which windows go down with a conversation that grew. one that shows the end stays at
// the end. of the rest, the oldest without the cursor is brought down; any other keeps its place and is marked,
// and so does one that holds a selection.
func (a *App) settleViews() {
	tail, oldest := a.tail(), uint64(0)
	for id, view := range a.windows {
		if view.surface == nil && !a.cursorIn(id) && (oldest == 0 || id < oldest) {
			oldest = id
		}
	}
	for id, view := range a.windows {
		if view.surface != nil {
			continue
		}
		if view.visualMode != "" {
			view.follow = false
		}
		if view.tail != 0 && tail > view.tail && !view.follow {
			if id == oldest && view.visualMode == "" {
				view.follow, view.chatCursor = true, -1
			} else {
				view.unseen = true
			}
		}
		view.tail = tail
		if view.follow {
			view.unseen = false
		}
	}
}

// unseenMark is the small label of a window that has more below, and where it is drawn.
func (a *App) unseenMark(place windowPlace) (label string, x, y int) {
	view := a.windows[place.id]
	if view == nil || view.surface != nil || !view.unseen {
		return "", 0, 0
	}
	label = " ↓ new message "
	if n := len(a.Session.Messages); a.busy || n > 0 && a.Session.Messages[n-1].Role == "assistant" {
		label = " ↓ new response "
	}
	width := len([]rune(label))
	if width > place.width {
		return "", 0, 0
	}
	return label, place.x + place.width - width, place.y + place.height - 1
}

// toEnd takes a window to the end of the conversation, where it goes on with what is written.
func (a *App) toEnd(id uint64) {
	view := a.windows[id]
	view.follow, view.unseen, view.chatCursor = true, false, -1
	if a.cursorIn(id) {
		a.ensureChatCursor()
	}
}
