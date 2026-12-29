package ui

import (
	"crypto/sha256"
	"slices"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/vim"
)

type mouseRowHit struct {
	source   mouseSource
	paint    [32]byte
	copy     [32]byte
	thinking bool
	user     string
	held     *question
	proposal *proposal
	call     *toolCall
	change   *fileChange
}

type mousePaneHit struct {
	owner                   *conversation
	input                   *vim.Buffer
	session                 string
	archives, width, height int
	view                    *conversationView
	place                   windowPlace
	offset                  int
	rows                    []mouseRowHit
	copyable                bool
	badge                   string
	badgeX, badgeY          int
	covers                  []windowRect
}

type mouseRowPress struct {
	pane      mousePaneHit
	hit       mouseRowHit
	x, y      int
	stamp     [32]byte
	badge     bool
	canceled  bool
	action    bool
	moved     bool
	selection *mouseSelection
}

func (a *App) mouseRowHit(row rendered, width int) mouseRowHit {
	hit := mouseRowHit{
		source: mouseSource{message: row.Message, line: row.Source, part: row.Part, section: row.Section, draft: row.Draft},
		paint:  sha256.Sum256([]byte(ansi.Strip(ansi.Truncate(row.Text, max(0, width-2), "")))), thinking: row.Thinking,
	}
	if row.Section == "waiting" {
		hit.held, hit.proposal, hit.call, hit.change = a.held, a.proposal, a.made(), a.offered()
	}
	return hit
}

func (a *App) recordMouseRows(place windowPlace, lines []rendered, start int) {
	hit := mousePaneHit{
		owner: a.shown, input: a.Prompt, session: a.Session.ID, archives: len(a.Session.Archives),
		width: a.width, height: a.height, view: a.windows[place.id], place: place, offset: start,
	}
	users := make(map[int]string)
	visible := lines[min(start, len(lines)):min(start+place.height, len(lines))]
	hit.copyable = mouseCopyBounds(visible, place.width-2) == nil
	for _, row := range visible {
		entry := a.mouseRowHit(row, place.width)
		if hit.copyable {
			entry.copy = mouseCopyStamp(row)
		}
		if index := row.Message; index >= 0 && index < len(a.Session.Messages) {
			message := a.Session.Messages[index]
			if message.Role == "user" && !message.Notice() {
				id, ok := users[index]
				if !ok {
					id = workspaceMessageID(a.Session, index)
					users[index] = id
				}
				entry.user = id
			}
		}
		hit.rows = append(hit.rows, entry)
	}

	hit.badge, hit.badgeX, hit.badgeY = a.unseenMark(place)
	for i, other := range a.mouseLayout {
		if other.id == place.id {
			for _, cover := range a.mouseLayout[i+1:] {
				hit.covers = append(hit.covers, cover.windowRect)
			}
			break
		}
	}

	a.mouseFrame = append(a.mouseFrame, hit)
}

func containsMouse(rect windowRect, x, y int) bool {
	return x >= rect.x && x < rect.x+rect.width && y >= rect.y && y < rect.y+rect.height
}

func (a *App) validMousePane(pane mousePaneHit, x, y int, badge bool) bool {
	if !a.regionInputAvailable() || pane.owner != a.shown || pane.input != a.Prompt || pane.session != a.Session.ID || pane.archives != len(a.Session.Archives) || pane.width != a.width || pane.height != a.height || a.windows[pane.place.id] != pane.view || pane.view.offset != pane.offset {
		return false
	}

	places := a.windowPlaces()
	for i := len(places) - 1; i >= 0; i-- {
		place := places[i]
		if !containsMouse(place.windowRect, x, y) {
			continue
		}
		if place != pane.place || pane.view.surface != nil {
			return false
		}
		label, bx, by := a.unseenMark(place)
		covered := label != "" && y == by && x >= bx
		return covered == badge && (!badge || label == pane.badge && bx == pane.badgeX && by == pane.badgeY)
	}
	return false
}

func sameMouseRow(before, after mouseRowHit) bool {
	if before.source.draft.attempt != nil {
		return before.source.draft == after.source.draft
	}
	return before.source == after.source && before.paint == after.paint && before.thinking == after.thinking &&
		before.held == after.held && before.proposal == after.proposal && before.call == after.call && before.change == after.change
}

// probeMouseRow validates the painted target without changing the pane's navigation.
func (a *App) probeMouseRow(press *mouseRowPress) bool {
	if press.badge {
		return true
	}
	if ref := press.hit.source.draft; ref.attempt != nil {
		return a.liveDrafts(len(a.Session.Messages)).source(ref) != nil
	}

	view := *press.pane.view
	rows := a.windowTranscript(&view, max(10, press.pane.place.width-5), a.cursorIn(press.pane.place.id))
	index := press.pane.offset + press.y - press.pane.place.y
	if index < 0 || index >= len(rows) || !sameMouseRow(press.hit, a.mouseRowHit(rows[index], press.pane.place.width)) {
		return false
	}
	return press.hit.user == "" || rows[index].Message < len(a.Session.Messages) && workspaceMessageID(a.Session, rows[index].Message) == press.hit.user
}

func (a *App) cancelMouseRow() {
	if press := a.mousePress; press != nil {
		press.canceled = true
		press.pane, press.hit, press.stamp = mousePaneHit{}, mouseRowHit{}, [32]byte{}
		press.badge = false
		press.action, press.selection = false, nil
	}
}

func (a *App) resetMouseRows() {
	a.cancelMouseRow()
	a.invalidateMouseSelection()
	a.mouseFrame, a.mouseLayout = nil, nil
}

func (a *App) reconcileMouseRows() {
	a.reconcileMouseSelection()
	if !a.pointerInputAvailable() || !slices.Equal(a.mouseLayout, a.windowPlaces()) {
		a.mouseFrame = nil
	}

	press := a.mousePress
	if press == nil || press.canceled {
		return
	}
	if !a.validMousePane(press.pane, press.x, press.y, press.badge) || press.action && !a.mouseRowAuthority(press) {
		press.action = false
	}
	if press.selection != nil && !a.validMouseSelection(press.selection, false) {
		press.selection = nil
	}
	if press.moved && press.selection == nil || !press.action && press.selection == nil {
		a.cancelMouseRow()
	}
}

func (a *App) finishMouseFrame() {
	a.reconcileMouseRows()
	press := a.mousePress
	if press == nil || press.canceled || press.badge || !press.action {
		return
	}
	for _, pane := range a.mouseFrame {
		if pane.place.id == press.pane.place.id {
			row := press.y - pane.place.y
			if row >= 0 && row < len(pane.rows) && sameMouseRow(press.hit, pane.rows[row]) {
				return
			}
		}
	}
	press.action = false
	if press.selection == nil {
		a.cancelMouseRow()
	}
}

func (a *App) beginMouseRow(m tea.MouseMsg) bool {
	if m.Action != tea.MouseActionPress || m.Button != tea.MouseButtonLeft || !a.regionInputAvailable() {
		return false
	}
	places := a.windowPlaces()
	for i := len(places) - 1; i >= 0; i-- {
		place := places[i]
		if !containsMouse(place.windowRect, m.X, m.Y) {
			continue
		}
		if a.windows[place.id].surface != nil {
			return false
		}

		press := &mouseRowPress{x: m.X, y: m.Y, canceled: true}
		a.mousePress = press
		for _, pane := range a.mouseFrame {
			if pane.place != place || slices.ContainsFunc(pane.covers, func(rect windowRect) bool { return containsMouse(rect, m.X, m.Y) }) {
				continue
			}
			press.pane = pane
			press.pane.rows, press.pane.covers = nil, nil
			press.badge = pane.badge != "" && m.Y == pane.badgeY && m.X >= pane.badgeX
			row := m.Y - place.y
			if !press.badge {
				if row < 0 || row >= len(pane.rows) {
					return true
				}
				press.hit = pane.rows[row]
			}
			if a.validMousePane(pane, m.X, m.Y, press.badge) && a.probeMouseRow(press) {
				if !press.badge && press.hit.source.draft.attempt == nil {
					press.stamp = a.mouseRowStamp(press.hit)
				}
				press.canceled = false
				press.action = true
				if !press.badge && !a.commandMode && !a.searchMode {
					press.selection = a.captureMouseSelection(pane, m.X, m.Y)
				}
			}
			break
		}
		return true
	}
	return false
}

func (a *App) finishMouseRow(m tea.MouseMsg) tea.Cmd {
	press := a.mousePress
	if m.Action == tea.MouseActionPress ||
		m.Action == tea.MouseActionRelease && m.Button != tea.MouseButtonLeft && m.Button != tea.MouseButtonNone {
		a.cancelMouseRow()
	}
	a.reconcileMouseRows()
	if !press.canceled && (m.X != press.x || m.Y != press.y || press.moved) {
		if m.Action != tea.MouseActionMotion && m.Action != tea.MouseActionRelease || m.Button != tea.MouseButtonLeft && m.Button != tea.MouseButtonNone {
			a.cancelMouseRow()
		} else {
			a.moveMouseSelection(press, m.X, m.Y)
		}
	}
	if m.Action != tea.MouseActionRelease || m.Button != tea.MouseButtonLeft && m.Button != tea.MouseButtonNone {
		return nil
	}

	a.mousePress = nil
	if press.canceled {
		return nil
	}
	if press.moved {
		a.mouseSelection = press.selection
		if a.Config.Appearance.MouseAutoCopy {
			return a.yankMouseSelection(true)
		}
		return nil
	}
	if !press.action || !a.probeMouseRow(press) {
		return nil
	}
	if press.badge {
		a.toEnd(press.pane.place.id)
		return nil
	}
	a.focusWindow(press.pane.place.id)
	a.chatCursor = press.pane.offset + press.y - press.pane.place.y
	a.chatColumn, a.selected = max(0, press.x-press.pane.place.x-2), press.hit.source.message
	a.revealCursor(len(a.rows))
	if a.openDraft(press.hit.source.draft) {
		return nil
	}
	if press.hit.user != "" {
		return a.editMessage(press.hit.user)
	}
	if press.hit.thinking {
		a.toggleThinking(a.selected)
	}
	if press.hit.source.section == "waiting" {
		return a.openRow()
	}
	return nil
}

func (a *App) mouseRowAuthority(press *mouseRowPress) bool {
	if press.badge {
		return true
	}
	hit := press.hit
	if ref := hit.source.draft; ref.attempt != nil {
		return a.liveDrafts(len(a.Session.Messages)).source(ref) != nil
	}
	if hit.source.section == "waiting" && (hit.held != a.held || hit.proposal != a.proposal || hit.call != a.made() || hit.change != a.offered()) {
		return false
	}
	return a.mouseRowStamp(hit) == press.stamp
}
