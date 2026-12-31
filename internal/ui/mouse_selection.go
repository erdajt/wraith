package ui

import (
	"crypto/sha256"
	"fmt"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

type mouseSelection struct {
	pane     mousePaneHit
	snapshot *mouseSnapshot
	guard    *mouseGuard
	from, to mousePoint
	ranges   []mouseRange
	focus    string
	window   uint64
	cursor   mousePoint
	promoted bool
}

func mouseCopyStamp(row rendered) [32]byte {
	h := sha256.New()
	source := mouseCopySource(row)
	fmt.Fprintf(h, "%d/%d/%d/%p/%d/", source.message, source.line, source.part, source.draft.attempt, source.draft.index)
	mouseHashText(h, source.section, source.draft.field)
	for _, span := range row.Copy {
		mouseHashText(h, span.Text, span.Before)
		fmt.Fprintf(h, "%d/%d/%d/%d/%d/", span.Start, span.Offset, span.Column, span.Width, span.Field)
	}
	return [32]byte(h.Sum(nil))
}

// mouseCopyRows projects the captured viewport without moving the real pane.
func (a *App) mouseCopyRows(pane mousePaneHit) []rendered {
	view := *pane.view
	rows := a.windowTranscript(&view, max(10, pane.place.width-5), a.cursorIn(pane.place.id))
	return rows[min(pane.offset, len(rows)):min(pane.offset+pane.place.height, len(rows))]
}

func (a *App) captureMouseSelection(pane mousePaneHit, x, y int) *mouseSelection {
	if !pane.copyable {
		return nil
	}
	rows := a.mouseCopyRows(pane)
	if len(rows) != len(pane.rows) || mouseCopyBounds(rows, pane.place.width-2) != nil {
		return nil
	}
	for i, row := range rows {
		if mouseCopyStamp(row) != pane.rows[i].copy {
			return nil
		}
	}
	snapshot, err := captureMouseRows(rows, pane.place.width-2)
	if err != nil || len(snapshot.rows) == 0 {
		return nil
	}
	guard := a.captureMouseGuard(snapshot)
	if guard == nil {
		return nil
	}

	pane.rows = nil
	selection := &mouseSelection{pane: pane, snapshot: snapshot, guard: guard, focus: a.focus, window: a.windowID}
	selection.from = mousePoint{y - pane.place.y, x - pane.place.x - 2}
	selection.from, selection.to = snapshot.bounds(selection.from, selection.from)
	_, selection.ranges = snapshot.selectText(selection.from, selection.to)
	return selection
}

// invalidateMouseSelection drops captured data but consumes a later yank instead of selecting different text.
func (a *App) invalidateMouseSelection() {
	if a.mouseSelection != nil {
		a.mouseSelection = &mouseSelection{}
	}
}

func (a *App) reconcileMouseSelection() {
	s := a.mouseSelection
	if s == nil || s.snapshot == nil {
		return
	}
	if s.pane.owner != a.shown || s.pane.session != a.Session.ID || s.pane.input != a.Prompt {
		a.mouseSelection = nil
	} else if !a.validMouseSelection(s, false) {
		a.invalidateMouseSelection()
	}
}

// validMouseSelection checks source history before accepting any newly projected fragments.
func (a *App) validMouseSelection(s *mouseSelection, project bool) bool {
	if s == nil || s.snapshot == nil || !a.regionInputAvailable() || a.commandMode || a.searchMode {
		return false
	}
	pane := s.pane
	if pane.owner != a.shown || pane.input != a.Prompt || pane.session != a.Session.ID || pane.archives != len(a.Session.Archives) || pane.width != a.width || pane.height != a.height || a.windows[pane.place.id] != pane.view || pane.view.offset != pane.offset || a.focus != s.focus || a.windowID != s.window {
		return false
	}
	if s.promoted && (a.chatCursor != s.cursor.row || a.chatColumn != s.cursor.column || a.visualMode != "" || !a.jumpHold) {
		return false
	}

	places := a.windowPlaces()
	index := -1
	for i, place := range places {
		if place == pane.place {
			index = i
			break
		}
	}
	if index < 0 || pane.view.surface != nil {
		return false
	}
	if len(places)-index-1 != len(pane.covers) {
		return false
	}
	for i, cover := range places[index+1:] {
		if cover.windowRect != pane.covers[i] {
			return false
		}
	}

	label, bx, by := a.unseenMark(pane.place)
	for _, span := range s.ranges {
		left, right, y := pane.place.x+2+span.left, pane.place.x+2+span.right, pane.place.y+span.row
		if label != "" && y == by && right > bx {
			return false
		}
		for _, cover := range places[index+1:] {
			if y >= cover.y && y < cover.y+cover.height && left < cover.x+cover.width && right > cover.x {
				return false
			}
		}
	}

	grown, ok := s.guard.update(a)
	if !ok {
		return false
	}
	var rows []rendered
	if len(grown) > 0 || project {
		rows = a.mouseCopyRows(pane)
		for _, source := range grown {
			if !s.snapshot.sourceMatches(rows, source, s.guard.messages) {
				s.guard.invalidate(source)
			}
		}
	}
	from, to := s.snapshot.bounds(s.from, s.to)
	for i := from.row; i <= to.row; i++ {
		row := s.snapshot.rows[i]
		if len(row.spans) > 0 && !s.guard.allows(row.source) {
			return false
		}
	}
	return !project || s.snapshot.matches(rows, s.from, s.to)
}

func (a *App) moveMouseSelection(press *mouseRowPress, x, y int) {
	s := press.selection
	if s == nil {
		a.cancelMouseRow()
		a.notice = "mouse selection unavailable; redraw or select a smaller view"
		return
	}
	s.to = mousePoint{y - s.pane.place.y, x - s.pane.place.x - 2}
	_, s.ranges = s.snapshot.selectText(s.from, s.to)
	if !a.validMouseSelection(s, true) {
		a.cancelMouseRow()
		return
	}

	if !press.moved {
		a.focusWindowAt(s.pane.place.id, true)
		a.chatCount, a.chatMotionPending, a.chatMotionCount = "", "", ""
		a.chatG, a.chatZ, a.visualMode = false, false, ""
		a.follow, a.jumpHold = false, true
		s.promoted, s.focus, s.window = true, a.focus, a.windowID
		press.moved, press.action = true, false
	}

	point, _ := s.snapshot.bounds(s.to, s.to)
	a.chatCursor, a.chatColumn = s.pane.offset+point.row, max(0, point.column)
	if a.chatCursor < len(a.rows) {
		a.chatColumn = min(a.chatColumn, max(0, ansi.StringWidth(a.rows[a.chatCursor].Text)-1))
	}
	a.selected = s.snapshot.rows[point.row].source.message
	s.cursor = mousePoint{a.chatCursor, a.chatColumn}
}

// takeMouseSelection ends a selection of the mouse and returns it, or none when what it covered changed.
func (a *App) takeMouseSelection() *mouseSelection {
	s := a.mouseSelection
	a.mouseSelection = nil
	if !a.validMouseSelection(s, true) {
		return nil
	}
	return s
}

func (a *App) yankMouseSelection(retain bool) tea.Cmd {
	s := a.takeMouseSelection()
	if s == nil {
		return nil
	}
	text, _ := s.snapshot.selectText(s.from, s.to)
	if text == "" {
		return nil
	}
	if retain {
		a.mouseSelection = s
	}
	return a.copyText(text, false)
}

// mouseSelectionRanges rejects stale source before the frame paints its highlight.
func (a *App) mouseSelectionRanges(place windowPlace, rows []rendered) []mouseRange {
	s := a.mouseSelection
	press := a.mousePress
	if press != nil && !press.canceled {
		s = press.selection
	}
	if s == nil || s.snapshot == nil || s.pane.place.id != place.id {
		return nil
	}
	if a.validMouseSelection(s, false) && s.snapshot.matches(rows, s.from, s.to) {
		if !s.promoted {
			return nil
		}
		return s.ranges
	}
	if press != nil && press.selection == s {
		press.selection = nil
		if press.moved || !press.action {
			a.cancelMouseRow()
		}
	} else {
		a.invalidateMouseSelection()
	}
	return nil
}
