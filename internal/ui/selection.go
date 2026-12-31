package ui

import (
	"fmt"
	"maps"
	"strings"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/editor"
)

// selectionBounds orders visual selection endpoints by row and column.
func (a *conversationView) selectionBounds() (int, int, int, int) {
	first, left, last, right := a.visualRow, a.visualColumn, a.chatCursor, a.chatColumn
	if first > last || first == last && left > right {
		first, last = last, first
		left, right = right, left
	}
	return first, left, last, right
}

// selectedText collects selected text, expanding any touched code block to its full command, with its private values
// filled in or as the references they are.
func (a *App) selectedText(filled bool) string {
	before := a.selectedDrafts(a.rows)
	lines := a.transcript(a.chatWidth())
	if a.visualMode == "" || !maps.Equal(before, a.selectedDrafts(lines)) {
		a.visualMode, a.notice = "", "preview changed; select the text again"
		return ""
	}
	first, left, last, right := a.selectionBounds()
	var out []string
	seen := map[string]bool{}
	drafts := map[draftRef]bool{}
	for row := max(0, first); row <= last && row < len(lines); row++ {
		entry := lines[row]
		if entry.Draft.attempt != nil {
			if !drafts[entry.Draft] {
				if source := a.liveDrafts(entry.Message).source(entry.Draft); source != nil {
					out = append(out, source.projection.body)
				}
				drafts[entry.Draft] = true
			}
			continue
		}
		if entry.Block >= 0 {
			id := fmt.Sprintf("%d:%d", entry.Message, entry.Block)
			if !seen[id] {
				blocks := editor.Blocks(a.messageAt(entry.Message))
				if entry.Block < len(blocks) {
					block := blocks[entry.Block]
					text := strings.TrimRight(block.Text, "\n")
					if filled && editor.Shell(block.Language) {
						if resolved, err := a.Variables.Shell(text); err == nil {
							text = resolved
						}
					} else if filled {
						text, _ = a.Variables.Expand(text)
					}
					out = append(out, text)
				}
				seen[id] = true
			}
			continue
		}

		text := ansi.Strip(entry.Text)
		start, end := 0, ansi.StringWidth(text)
		if a.visualMode == "visual" {
			if row == first {
				start = left
			}
			if row == last {
				end = min(end, right+1)
			}
		}
		out = append(out, ansi.Cut(text, start, end))
	}
	return strings.Join(out, "\n")
}

// selectedDrafts includes clipped segments so a moving suffix cannot reuse old coordinates.
func (a *conversationView) selectedDrafts(lines []rendered) map[textAnchor]bool {
	first, _, last, _ := a.selectionBounds()
	selected := map[textAnchor]bool{}
	for i := max(0, first); i <= last && i < len(lines); i++ {
		line := lines[i]
		if line.Draft.attempt != nil {
			selected[textAnchor{draft: line.Draft}] = true
			if line.Part != 0 {
				selected[textAnchor{draft: line.Draft, source: line.Source, part: line.Part}] = true
			}
		}
	}
	return selected
}

// yank copies the visual selection or selected message to the configured registers.
func (a *App) yank() tea.Cmd {
	text := ""
	if a.visualMode != "" {
		text = a.selectedText(true)
		if a.visualMode == "" {
			return nil
		}
	} else if a.selected >= 0 && a.selected < len(a.Session.Messages) {
		text = a.messageAt(a.selected)
	}
	if text == "" {
		a.notice = "nothing selected"
		return nil
	}
	linewise := a.visualMode == "visual-line"
	a.visualMode = ""
	return a.copyText(text, linewise)
}

// pinSelection pins what is selected where the focus is, as /pin does. private values stay references, since a pin goes
// to the model.
func (a *App) pinSelection() tea.Cmd {
	text := ""
	if a.mouseSelection != nil {
		text = a.takeMouseSelection()
	} else if left, right := a.Prompt.Selection(); a.focus == "prompt" && left >= 0 {
		text = string(a.Prompt.Text[left:min(right, len(a.Prompt.Text))])
		a.Prompt.Mode, a.Prompt.Pos = "normal", left
	} else if a.focus == "chat" && a.visualMode != "" {
		text = a.selectedText(false)
		if a.visualMode == "" {
			return nil
		}
		a.visualMode = ""
	}
	if strings.TrimSpace(text) == "" {
		a.notice = "nothing selected"
		return nil
	}
	return a.runNativeCommand("pin", text)
}

// copyText updates the prompt register and optionally writes to the system clipboard.
func (a *App) copyText(text string, linewise bool) tea.Cmd {
	a.Prompt.Register = []rune(text)
	a.Prompt.Linewise = linewise
	a.visualMode = ""
	a.notice = fmt.Sprintf("%d characters copied to wraith register", utf8.RuneCountInString(text))
	if linewise {
		text = strings.TrimSuffix(text, "\n")
	}
	return a.copyClipboard(text, true)
}

// selectionLine highlights selected display columns or the entirety of a touched code block.
func (a *conversationView) selectionLine(text string, row int, p palette, lines []rendered) string {
	if a.visualMode == "" {
		return text
	}

	first, left, last, right := a.selectionBounds()
	blockSelected := visualBlockRow(lines, row, first, last)
	if (row < first || row > last) && !blockSelected {
		return text
	}

	width := ansi.StringWidth(text)
	start, end := 0, width
	if a.visualMode == "visual" && !visualBlockRow(lines, row, first, last) {
		if row == first {
			start = left
		}
		if row == last {
			end = min(end, right+1)
		}
	}

	return selectionRange(text, start, end, p)
}

func selectionRange(text string, start, end int, p palette) string {
	style := "\x1b[" + color(p.Ink, false) + ";" + color(p.Second, true) + "m"
	return ansi.Cut(text, 0, start) + style + ansi.Strip(ansi.Cut(text, start, end)) + reset + ansi.Cut(text, end, ansi.StringWidth(text))
}

// visualBlockRow reports whether a row belongs to a code block touched by the selection.
func visualBlockRow(lines []rendered, row, first, last int) bool {
	if row < 0 || row >= len(lines) || lines[row].Block < 0 && lines[row].Draft.attempt == nil {
		return false
	}
	block := lines[row]
	for i := max(0, first); i <= last && i < len(lines); i++ {
		if block.Draft.attempt != nil {
			if lines[i].Draft == block.Draft {
				return true
			}
			continue
		}
		if lines[i].Message == block.Message && lines[i].Block == block.Block {
			return true
		}
	}
	return false
}
