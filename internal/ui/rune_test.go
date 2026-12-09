package ui

import (
	"context"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/session"
)

// TestShippedBlocksCommandListsAndActsOnWhatTheAssistantSuggested reaches the suggested commands through the
// package that owns the command: the list, a block chosen by its words, and enter on a response.
func TestShippedBlocksCommandListsAndActsOnWhatTheAssistantSuggested(t *testing.T) {
	a := fixture(t)
	a.Update(tea.WindowSizeMsg{Width: 140, Height: 44})
	a.Session.Messages = []session.Message{
		{Role: "user", Content: "look around"},
		{Role: "assistant", Content: "try these:\n```sh\nprintf one\n```\nthen\n```sh\nprintf two\n```\nwhich prints:\n```\ntwo\n```"},
	}
	ready := shipped(t, a, "")
	shown := func(text string) func() bool {
		return func() bool { return strings.Contains(ansi.Strip(a.View()), text) }
	}
	var listed, chosen, here string
	var ran string
	runWorkspace(t, a, ready, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := settled(ctx, loop, func() bool { return offered(a, "send_message") && len(a.pluginManifest.Listeners["jobs_changed"]) > 0 }); err != nil {
			return err
		}
		loop(func() tea.Cmd { return a.runCommand("/blocks") })
		if err := settled(ctx, loop, shown("suggested commands")); err != nil {
			return err
		}
		loop(func() tea.Cmd {
			listed = ansi.Strip(a.View())
			return a.key(key("j"))
		})
		loop(func() tea.Cmd { return a.key(tea.KeyMsg{Type: tea.KeyEnter}) })
		if err := settled(ctx, loop, shown("sh · printf two")); err != nil {
			return err
		}
		loop(func() tea.Cmd {
			chosen = ansi.Strip(a.View())
			return a.key(tea.KeyMsg{Type: tea.KeyEsc})
		})
		loop(func() tea.Cmd { return a.key(tea.KeyMsg{Type: tea.KeyEsc}) })
		if err := settled(ctx, loop, func() bool { return a.pluginDialog == nil }); err != nil {
			return err
		}
		loop(func() tea.Cmd { return a.runCommand("/blocks view 2") })
		if err := settled(ctx, loop, func() bool { return a.popup != nil && a.popup.Kind == "block-preview" }); err != nil {
			return err
		}
		loop(func() tea.Cmd {
			ran = strings.TrimSpace(a.selectedBlock.Text)
			a.popup = nil
			a.focus = "chat"
			for row, line := range a.transcript(a.chatWidth()) {
				if line.Message == 1 && line.Block < 0 {
					a.chatCursor = row
					break
				}
			}
			return a.key(tea.KeyMsg{Type: tea.KeyEnter})
		})
		if err := settled(ctx, loop, shown("suggested commands")); err != nil {
			return err
		}
		loop(func() tea.Cmd {
			here = ansi.Strip(a.View())
			return nil
		})
		return nil
	})

	if !strings.Contains(listed, "1 · sh · printf one") || !strings.Contains(listed, "2 · sh · printf two") || strings.Contains(listed, "3 · ") {
		t.Fatalf("/blocks does not list exactly the suggested commands:\n%s", listed)
	}
	for _, action := range []string{"edit", "run", "view"} {
		if !strings.Contains(chosen, action) {
			t.Fatalf("a chosen block does not offer to %s it:\n%s", action, chosen)
		}
	}
	if ran != "printf two" {
		t.Fatalf("a block named by its number opened %q", ran)
	}
	if !strings.Contains(here, "1 · sh · printf one") {
		t.Fatalf("enter on a response did not offer its commands:\n%s", here)
	}
}
