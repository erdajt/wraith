package ui

import (
	"crypto/sha256"
	"fmt"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/editor"
)

// maxFences bounds what one list of the code blocks on screen holds.
const maxFences = 500

// fenceID names a code block by its place and its text, so that it means nothing once either changed.
func fenceID(message, index int, text string) string {
	return fmt.Sprintf("%d:%d:%.4x", message, index, sha256.Sum256([]byte(text)))
}

// fences lists the newest code blocks of the assistant's answers, the one being written included, oldest first. number
// is the one the conversation draws beside it, which only a command has.
func (a *App) fences() []any {
	items, number := []any{}, 0
	for mi := range len(a.Session.Messages) + 1 {
		if mi < len(a.Session.Messages) && a.Session.Messages[mi].Role != "assistant" {
			continue
		}
		for bi, b := range editor.Blocks(a.messageAt(mi)) {
			text := strings.TrimSpace(b.Text)
			first, _, _ := strings.Cut(text, "\n")
			item := map[string]any{
				"id": fenceID(mi, bi, b.Text), "language": b.Language, "first": ansi.Truncate(first, 200, "…"), "lines": strings.Count(text, "\n") + 1,
				"message": mi, "answer": turn(a.Session.Messages, mi), "selected": mi == a.selected,
			}
			if b.Suggested() {
				number++
				item["number"] = number
			}
			items = append(items, item)
		}
	}
	return items[max(0, len(items)-maxFences):]
}

// fence finds a code block of the conversation on screen by its id.
func (a *App) fence(id string) (block editor.Block, found bool) {
	var mi, bi int
	if _, err := fmt.Sscanf(id, "%d:%d:", &mi, &bi); err != nil {
		return block, false
	}
	blocks := editor.Blocks(a.messageAt(mi))
	if bi < 0 || bi >= len(blocks) || fenceID(mi, bi, blocks[bi].Text) != id {
		return block, false
	}
	return blocks[bi], true
}

// openAnswer tells packages that the user opened an answer or a code block in it. where none listens a block is shown.
func (a *App) openAnswer(line rendered) tea.Cmd {
	data := map[string]any{"message": line.Message}
	if line.Block >= 0 {
		blocks := editor.Blocks(a.messageAt(line.Message))
		if line.Block >= len(blocks) {
			a.notice = "block is still streaming"
			return nil
		}
		text := blocks[line.Block].Text
		data["block"] = fenceID(line.Message, line.Block, text)
		if len(a.pluginManifest.Listeners["row_opened"]) == 0 {
			a.showText("block-preview", "code block", text)
			a.popup.Hints = "esc returns"
			return nil
		}
	}
	if len(a.pluginManifest.Listeners["row_opened"]) == 0 {
		return nil
	}
	opened, err := a.queuePluginData("", "row_opened", "", data, nil)
	if err != nil {
		a.notice = err.Error()
	}
	return opened
}

// messageAt returns user-facing content for a saved or currently streaming message.
// it is the text the conversation draws, so a block's place in one is its place in the other.
func (a *App) messageAt(index int) string {
	messages := a.Session.Messages
	if index == len(messages) && a.busy {
		messages = append(slices.Clip(messages), a.partial)
	}
	if index >= 0 && index < len(messages) {
		if d := a.liveDrafts(index); d != nil {
			return mentioned(messages, d.text)
		}
		return display(messages, index)
	}
	return ""
}
