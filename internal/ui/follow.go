package ui

// tail grows whenever the conversation on screen grows at its end.
func (a *App) tail() uint64 {
	return uint64(len(a.Session.Messages))<<32 | uint64(len(a.partial.Content)+len(a.partial.Thinking))
}

// cursorIn reports whether the user's cursor is in a conversation window.
func (a *App) cursorIn(id uint64) bool {
	return id == a.windowID && a.focus == "chat"
}

// settleViews brings the oldest window without the cursor down when the conversation grew and marks the rest. one that
// is at the end already forgets where the cursor was, or it would go back there when it gets the cursor again.
func (a *App) settleViews(places []windowPlace) {
	tail, oldest := a.tail(), uint64(0)
	var attempt *draftAttempt
	var revision uint64
	if d := a.drafts; d != nil {
		attempt, revision = d.attempt, d.revision
	}

	for _, place := range places {
		if view := a.windows[place.id]; view.surface == nil && !view.jumpHold && !a.cursorIn(place.id) && (oldest == 0 || place.id < oldest) {
			oldest = place.id
		}
	}

	for id, view := range a.windows {
		if view.surface != nil {
			continue
		}

		if view.visualMode != "" {
			view.follow = false
		}

		grew := a.drafts != nil && len(a.drafts.sources) > 0 && revision > 0 && (attempt != view.draftAttempt || revision > view.draftRevision)
		if view.tail != 0 && (tail > view.tail || grew) {
			if view.follow && !a.cursorIn(id) {
				view.chatCursor = -1
			} else if !view.follow && id == oldest && view.visualMode == "" {
				view.follow, view.chatCursor = true, -1
			} else if !view.follow {
				view.unseen = true
			}
		}

		view.tail = tail
		view.draftAttempt, view.draftRevision = attempt, revision
		if view.follow {
			view.unseen, view.jumpHold = false, false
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
	view.jumpHold = false
	view.follow, view.unseen, view.chatCursor, view.visualMode = true, false, -1, ""
	if a.cursorIn(id) {
		a.ensureChatCursor()
	}
}
