package ui

import (
	"fmt"
	"path/filepath"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/editor"
)

// blockActions opens edit, run and preview actions for a selected code block.
func (a *App) blockActions(block editor.Block) tea.Cmd {
	a.selectedBlock = block
	a.popup = &menu{Kind: "block-actions", Title: "code block · " + block.Language, Items: []item{{"edit", "edit", "save to stage in scratch shell"}, {"run", "run", "review and capture output"}, {"view", "view", "show the full block"}}}
	return nil
}

// blockAction edits, previews or runs the selected block after an explicit user choice.
func (a *App) blockAction(action string) tea.Cmd {
	b := a.selectedBlock
	switch action {
	case "edit":
		return a.edit("block", b.Language, b.Text, -1)
	case "view":
		a.showText("block-preview", "code block", b.Text)
		a.popup.Hints = "esc returns"
	case "run":
		if a.demo {
			a.notice = "command execution is disabled in demo mode"
			return nil
		}
		if a.busy {
			// a block run by hand takes the turn while it runs, so it starts once the assistant's turn is over.
			return a.afterTurn("run", "your block", func() tea.Cmd {
				a.selectedBlock = b
				return a.blockAction("run")
			})
		}

		if strings.Contains(b.Text, "wraith::") && editor.Extension(b.Language) != ".sh" {
			a.notice = "review substituted source in your editor before staging"
			return a.edit("block", b.Language, b.Text, -1)
		}

		path, command, err := editor.Stage(filepath.Join(a.Paths.Data, "snippets"), b.Language, b.Text)
		if err != nil {
			a.notice = err.Error()
			return nil
		}
		if command == "" {
			a.notice = "saved " + path + "; no interpreter mapped"
			return nil
		}
		a.setAside()
		a.proposal = &proposal{Command: command, Text: b.Text, Language: b.Language, Source: "block"}
		return a.runApproved()
	}
	return nil
}

// selectedBlocks opens actions for a single code block or a picker for multiple blocks.
func (a *App) selectedBlocks() tea.Cmd {
	index := a.selected
	if index < 0 || index >= len(a.Session.Messages) || a.Session.Messages[index].Role != "assistant" {
		a.notice = "select an assistant response containing code"
		return nil
	}

	// only a command the assistant suggests is offered; other fences are source, data or output.
	blocks := editor.Blocks(a.messageAt(index))
	items := []item{}
	last := -1
	for i, b := range blocks {
		if !b.Suggested() {
			continue
		}
		first, _, _ := strings.Cut(b.Text, "\n")
		items = append(items, item{Label: b.Language + " · " + first, Value: fmt.Sprintf("%d:%d", index, i)})
		last = i
	}
	if len(items) == 1 {
		return a.blockActions(blocks[last])
	}
	if len(items) == 0 {
		a.notice = "the selected response suggests no command"
		return nil
	}
	a.popup = &menu{Kind: "blocks", Title: "response blocks · choose edit or run", Items: items}
	return nil
}
