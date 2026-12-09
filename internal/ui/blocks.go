package ui

import (
	"fmt"
	"path/filepath"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/editor"
)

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

// suggested lists the commands the assistant suggested and that can still be run, oldest first.
// other fences are source, data or output and are never offered.
func (a *App) suggested() []any {
	items := []any{}
	for mi := range a.Session.Messages {
		if a.Session.Messages[mi].Role != "assistant" {
			continue
		}
		for bi, b := range editor.Blocks(a.messageAt(mi)) {
			if !b.Suggested() {
				continue
			}
			first, _, _ := strings.Cut(strings.TrimSpace(b.Text), "\n")
			items = append(items, map[string]any{
				"id": fmt.Sprintf("%d:%d", mi, bi), "number": len(items) + 1, "language": b.Language, "first": first, "text": b.Text,
				"message": mi, "answer": turn(a.Session.Messages, mi), "selected": mi == a.selected,
			})
		}
	}
	return items
}

// actOnBlock edits, runs or shows the suggested command an extension named by its id.
func (a *App) actOnBlock(id, action string) tea.Cmd {
	var mi, bi int
	if _, err := fmt.Sscanf(id, "%d:%d", &mi, &bi); err != nil || mi < 0 || mi >= len(a.Session.Messages) {
		a.notice = "that command is no longer in the conversation"
		return nil
	}
	blocks := editor.Blocks(a.messageAt(mi))
	if bi < 0 || bi >= len(blocks) || !blocks[bi].Suggested() {
		a.notice = "that command is no longer in the conversation"
		return nil
	}
	a.selectedBlock = blocks[bi]
	return a.blockAction(action)
}
