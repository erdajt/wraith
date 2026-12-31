package ui

import (
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/vim"
	"github.com/mattn/go-runewidth"
)

// moveChatText applies vim motions to transcript text and maps the cursor and yank range back to display cells. a
// search for a character never leaves its row, so it reads no other.
func (a *App) moveChatText(key string, count int) tea.Cmd {
	a.ensureChatCursor()
	lines := a.transcript(a.chatWidth())
	top, shown := 0, lines
	last := a.chatMotionPending[max(0, len(a.chatMotionPending)-1):]
	if len(lines) > 0 && (last != "" && strings.Contains("fFtT", last) || strings.Contains("^fFtT;,", key)) {
		top, shown = a.chatCursor, lines[a.chatCursor:a.chatCursor+1]
	}
	plain := make([]string, 0, len(shown))
	position := 0
	for i, line := range shown {
		text := ansi.Strip(line.Text)
		plain = append(plain, text)
		if i < a.chatCursor-top {
			position += len([]rune(text)) + 1
		}
		if i == a.chatCursor-top {
			cells := 0
			for _, r := range text {
				if cells >= a.chatColumn {
					break
				}
				cells += runewidth.RuneWidth(r)
				position++
			}
		}
	}

	b := vim.New()
	b.Text = []rune(strings.Join(plain, "\n"))
	b.Pos = min(position, len(b.Text))
	b.Mode = "normal"
	b.Pending = a.chatMotionPending
	b.Count, b.OperatorCount, b.LastFind = a.chatCount, a.chatMotionCount, a.chatFind
	if b.Pending == "" && count > 1 {
		b.Count = strconv.Itoa(count)
	}
	b.Key(key, typed(key))
	a.chatMotionPending, a.chatCount, a.chatMotionCount, a.chatFind = b.Pending, b.Count, b.OperatorCount, b.LastFind
	if b.Mode == "search" {
		a.searchMode, a.command = true, ""
		return nil
	}
	a.chatCursor, a.chatColumn = top, 0
	for _, r := range b.Text[:b.Pos] {
		if r == '\n' {
			a.chatCursor++
			a.chatColumn = 0
		} else {
			a.chatColumn += runewidth.RuneWidth(r)
		}
	}
	if len(lines) > 0 {
		a.selected = lines[min(a.chatCursor, len(lines)-1)].Message
	}
	a.revealCursor(len(lines))

	if b.Yanked && len(b.Register) > 0 {
		first, left := textPosition(b.Text, b.YankStart)
		last, right := textPosition(b.Text, max(b.YankStart, b.YankEnd-1))
		a.visualRow, a.visualColumn = top+first, left
		savedRow, savedColumn := a.chatCursor, a.chatColumn
		a.chatCursor, a.chatColumn, a.visualMode = top+last, right, "visual"
		text := a.selectedText(nil)
		a.chatCursor, a.chatColumn = savedRow, savedColumn
		return a.copyText(text, b.Linewise)
	}
	return nil
}

// textPosition converts a rune offset to a row and display column.
func textPosition(text []rune, end int) (row, column int) {
	for _, r := range text[:min(end, len(text))] {
		if r == '\n' {
			row++
			column = 0
		} else {
			column += runewidth.RuneWidth(r)
		}
	}
	return
}
