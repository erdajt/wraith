package ui

import (
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/editor"
)

// messageAt returns user-facing content for a saved or currently streaming message.
// it is the text the conversation draws, so a block's place in one is its place in the other.
func (a *App) messageAt(index int) string {
	messages := a.Session.Messages
	if index == len(messages) && a.busy {
		messages = append(slices.Clip(messages), a.partial)
	}
	if index >= 0 && index < len(messages) {
		if d := a.liveDrafts(index); d != nil {
			return mentioned(messages, d.prose)
		}
		return display(messages, index)
	}
	return ""
}

// editCursorBlock opens the complete code block under the conversation cursor in the editor.
func (a *App) editCursorBlock(line rendered) tea.Cmd {
	blocks := editor.Blocks(a.messageAt(line.Message))
	if line.Block < 0 || line.Block >= len(blocks) {
		a.notice = "block is still streaming"
		return nil
	}
	block := blocks[line.Block]
	return a.edit("block", block.Language, strings.TrimRight(block.Text, "\n"), -1)
}
