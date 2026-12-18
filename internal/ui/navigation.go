package ui

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/mattn/go-runewidth"
)

// jumpSelected moves the viewport and cursor to the selected message's first row.
func (a *App) jumpSelected() {
	selected := a.selected
	lines := a.transcript(a.chatWidth())
	a.selected = selected
	a.selectMessageRow(lines, selected)
}

// selectMessageRow applies a message position only when it has a rendered row.
func (v *conversationView) selectMessageRow(lines []rendered, index int) bool {
	for i, line := range lines {
		if line.Message == index {
			v.selected, v.offset, v.chatCursor, v.chatColumn = index, i, i, 0
			v.follow, v.jumpHold = false, false
			return true
		}
	}
	return false
}

// findNext moves the chat cursor to the next search match, wrapping in either direction.
func (a *App) findNext(reverse bool) {
	if a.search == "" {
		return
	}

	lines := a.transcript(a.chatWidth())
	if len(lines) == 0 {
		return
	}
	type match struct{ row, column int }
	var matches []match
	for row, line := range lines {
		runes := []rune(ansi.Strip(line.Text))
		needle := []rune(a.search)
		for i := 0; i+len(needle) <= len(runes); i++ {
			if strings.EqualFold(string(runes[i:i+len(needle)]), a.search) {
				matches = append(matches, match{row, runewidth.StringWidth(string(runes[:i]))})
			}
		}
	}
	if len(matches) == 0 {
		a.notice = "no match: " + a.search
		return
	}
	a.ensureChatCursor()
	chosen := matches[0]
	if reverse {
		chosen = matches[len(matches)-1]
		for i := len(matches) - 1; i >= 0; i-- {
			m := matches[i]
			if m.row < a.chatCursor || m.row == a.chatCursor && m.column < a.chatColumn {
				chosen = m
				break
			}
		}
	} else {
		for _, m := range matches {
			if m.row > a.chatCursor || m.row == a.chatCursor && m.column > a.chatColumn {
				chosen = m
				break
			}
		}
	}
	a.chatCursor, a.chatColumn = chosen.row, chosen.column
	a.selected = lines[chosen.row].Message
	a.revealCursor(len(lines))
	a.notice = "match: " + a.search
}
