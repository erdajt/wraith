package ui

import (
	"github.com/erdajt/wraith/internal/contextual"
	"github.com/erdajt/wraith/internal/session"
)

// sameMessage reports whether two messages say the same, their calls included.
func sameMessage(a, b session.Message) bool {
	return a.Role == b.Role && a.Thinking == b.Thinking && contextual.Put(a) == contextual.Put(b)
}

// remapConversation carries retained message anchors across compaction and forks.
func (a *App) remapConversation(old, next []session.Message) {
	a.resetMouseRows()
	a.mouseSelection = nil
	mapping := make(map[int]int, len(next))
	before := len(old) - 1
	if len(next) <= len(old) {
		prefix := true
		for i, message := range next {
			if !sameMessage(message, old[i]) {
				prefix = false
				break
			}
		}
		if prefix {
			before = len(next) - 1
		}
	}
	for after := len(next) - 1; after >= 0; after-- {
		for before >= 0 {
			message := old[before]
			index := before
			before--
			if sameMessage(message, next[after]) {
				mapping[index] = after
				break
			}
		}
	}

	for _, view := range a.windows {
		if view.surface != nil {
			continue
		}
		view.rows = append([]rendered(nil), view.rows...)
		if view.visualMode != "" {
			first, _, last, _ := view.selectionBounds()
			for i := max(0, first); i <= last && i < len(view.rows); i++ {
				if _, kept := mapping[view.rows[i].Message]; !kept {
					view.visualMode = ""
					break
				}
			}
		}
		for i := range view.rows {
			row := &view.rows[i]
			if row.Message < 0 {
				continue
			}
			if index, kept := mapping[row.Message]; kept {
				row.Message = index
				continue
			}
			nearest, distance := max(0, len(next)-1), len(old)+1
			for before, after := range mapping {
				d := before - row.Message
				if d < 0 {
					d = -d
				}
				if d < distance || d == distance && after < nearest {
					nearest, distance = after, d
				}
			}
			row.Message, row.Section, row.Source, row.Cell = nearest, "header", 0, 0
		}
		view.chatMotionPending, view.chatMotionCount, view.chatCount = "", "", ""
		view.chatG, view.chatZ = false, false
	}
	a.keyPending = nil
}
