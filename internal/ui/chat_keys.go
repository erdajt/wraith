package ui

import (
	"strconv"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

// ensureChatCursor initializes and clamps the chat cursor, then brings it into view. a window at the end of a
// conversation that has a request waiting starts on that request's row.
func (a *App) ensureChatCursor() {
	lines := a.transcript(a.chatWidth())
	if a.chatCursor < 0 {
		a.chatCursor = a.offset
		if a.follow {
			a.chatCursor = max(0, len(lines)-a.chatHeight())
			a.offset = a.chatCursor
		}
		if n := len(lines); a.follow && n > 0 && lines[n-1].Section == "waiting" {
			a.chatCursor = n - 1
		}
	}
	a.chatCursor = max(0, min(a.chatCursor, len(lines)-1))
	if len(lines) > 0 {
		a.selected = lines[a.chatCursor].Message
	}
	a.revealCursor(len(lines))
}

// revealCursor adjusts the conversation viewport to keep the cursor visible.
func (a *App) revealCursor(count int) {
	a.jumpHold = false
	if a.chatCursor < a.offset {
		a.offset = a.chatCursor
	}
	if a.chatCursor >= a.offset+a.chatHeight() {
		a.offset = a.chatCursor - a.chatHeight() + 1
	}

	end := max(0, count-a.chatHeight())
	a.offset = max(0, min(a.offset, end))
	a.follow = a.offset >= end && a.visualMode == ""
	if a.follow {
		a.unseen = false
	}
}

// chatKey handles counted conversation motions, selection and message actions.
func (a *App) chatKey(k tea.KeyMsg) tea.Cmd {
	key := k.String()
	if key != "y" {
		a.mouseSelection = nil
	}
	if a.chatMotionPending != "" {
		return a.moveChatText(key, 1)
	}

	if a.chatZ {
		a.chatZ = false
		if key == "a" {
			a.toggleThinking(a.selected)
			return nil
		}
	}

	if key == "z" && a.Config.Keys["thinking_toggle"] == "za" {
		a.chatZ = true
		return nil
	}
	if key == a.Config.Keys["thinking_toggle"] {
		a.toggleThinking(a.selected)
		return nil
	}

	if a.chatMotionPending == "" {
		switch key {
		case "enter":
			if a.chatCursor >= 0 && a.chatCursor < len(a.rows) && a.openDraft(a.rows[a.chatCursor].Draft) {
				return nil
			}
			a.ensureChatCursor()
			lines := a.transcript(a.chatWidth())
			if len(lines) > 0 && a.openDraft(lines[a.chatCursor].Draft) {
				return nil
			}
			if len(lines) > 0 && lines[a.chatCursor].Section == "waiting" {
				held, change := a.held, a.offered()
				cmd := a.openRow()
				if d := held.asksFor(); d != nil && d.spec.Enter != "" && a.asking() == d {
					return tea.Batch(cmd, held.answer(a.popup, d.spec.Enter))
				}
				if held != nil && a.held == nil && change != nil && a.offered() == change && a.popup.asks("change") {
					return a.changeAction("edit")
				}
				return cmd
			}
			if a.selected >= 0 && a.selected < len(a.Session.Messages) {
				if message := a.Session.Messages[a.selected]; message.Role == "user" && !message.Notice() {
					return a.confirmFork(a.selected)
				}

				if e := a.Session.Messages[a.selected].Evidence; e != nil {
					if e.Target != "" {
						return a.edit("file", "", e.Target, -1)
					}
					if e.Diff != "" {
						a.notice = "this older row has no original file path"
						return nil
					}
				}
			}
			if len(lines) > 0 && lines[a.chatCursor].Block >= 0 {
				return a.editCursorBlock(lines[a.chatCursor])
			}
			return a.runCommand("blocks here")
		case "i":
			a.focus, a.Prompt.Mode = "prompt", "insert"
			return nil
		case "?":
			return a.runCommand("help")
		}
	}
	return a.chatInput(k)
}

// chatInput navigates transcript text without opening editors or running workspace commands.
func (a *App) chatInput(k tea.KeyMsg) tea.Cmd {
	key := k.String()
	if key == "y" && a.mouseSelection != nil {
		return a.yankMouseSelection(false)
	}
	a.mouseSelection = nil

	if a.visualMode != "" && (key == "y" || key == "Y") {
		return a.yank()
	}
	if a.chatMotionPending != "" {
		return a.moveChatText(key, 1)
	}
	if a.chatG && (key == "t" || key == "T") {
		a.chatG, a.chatCount = false, ""
		if key == "T" {
			return a.turnTo(-1)
		}
		return a.turnTo(1)
	}

	if len(key) == 1 && key[0] >= '0' && key[0] <= '9' && (key != "0" || a.chatCount != "") {
		if len(a.chatCount) < 6 {
			a.chatCount += key
		}
		return nil
	}

	count, _ := strconv.Atoi(a.chatCount)
	count = max(1, count)
	a.chatCount = ""
	if key != "g" {
		a.chatG = false
	}

	a.ensureChatCursor()
	lines := a.transcript(a.chatWidth())
	switch key {
	case "v", "V":
		mode := "visual"
		if key == "V" {
			mode = "visual-line"
		}
		if a.visualMode == mode {
			a.visualMode = ""
		} else {
			a.visualMode = mode
			a.visualRow = a.chatCursor
			a.visualColumn = a.chatColumn
		}
	case "esc":
		a.visualMode = ""
	case "y":
		if a.visualMode != "" {
			return a.yank()
		}
		return a.moveChatText(key, count)
	case "Y":
		return a.moveChatText(key, count)
	case "j", "down":
		a.chatCursor += count
	case "k", "up":
		a.chatCursor -= count
	case "h", "left":
		a.chatColumn = max(0, a.chatColumn-count)
	case "l", "right":
		a.chatColumn += count
	case "0", "home":
		a.chatColumn = 0
	case "$", "end":
		if len(lines) > 0 {
			a.chatColumn = max(0, ansi.StringWidth(lines[a.chatCursor].Text)-1)
		}
	case "ctrl+d", "pgdown":
		a.chatCursor += count * max(1, a.chatHeight()/2)
	case "ctrl+u", "pgup":
		a.chatCursor -= count * max(1, a.chatHeight()/2)
	case "g":
		if a.chatG {
			a.chatCursor = 0
			a.chatColumn = 0
			a.chatG = false
		} else {
			a.chatG = true
		}
	case "G":
		a.chatCursor = max(0, len(lines)-1)
	case "]":
		a.stepMessage(1)
		return nil
	case "[":
		a.stepMessage(-1)
		return nil
	case "/":
		a.searchMode = true
		a.command = ""
	case "n":
		a.findNext(false)
		return nil
	case "N":
		a.findNext(true)
		return nil
	case "^", "{", "}", "w", "W", "b", "B", "e", "E", "f", "F", "t", "T", "%":
		return a.moveChatText(key, count)
	}

	a.chatCursor = max(0, min(a.chatCursor, len(lines)-1))
	if len(lines) > 0 {
		a.chatColumn = min(a.chatColumn, max(0, ansi.StringWidth(lines[a.chatCursor].Text)-1))
		a.selected = lines[a.chatCursor].Message
	}
	a.revealCursor(len(lines))
	return nil
}
