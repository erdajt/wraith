package ui

import (
	"context"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// TestThePageOfAPackageStaysWhenTheConversationChanges when an agent is shown, the user goes back, and after a clear.
func TestThePageOfAPackageStaysWhenTheConversationChanges(t *testing.T) {
	a := pluginFixture(t, `
local last
wraith.commands.create("away", function() wraith.windows.close(last) end)
wraith.commands.create("page", function()
  last = wraith.windows.open(wraith.buffers.create({ name = "page", lines = { "a page" } }), { position = "right" })
end)`)
	a.width, a.height = 100, 30
	seen := modelCalls(a, func(string) string { return "noted" })
	quiet(a)
	c, first, err := a.startConversation(conversationSpec{Prompt: "look", Label: "scout"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	pages := func() (n int) {
		for _, view := range a.windows {
			if view.surface != nil {
				n++
			}
		}
		return n
	}
	runWorkspace(t, a, first, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := sent(ctx, seen, "look"); err != nil {
			return err
		}
		if err := settled(ctx, loop, func() bool { return c.ended }); err != nil {
			return err
		}
		loop(func() tea.Cmd { return a.runCommand("page") })
		for _, step := range []func() tea.Cmd{
			func() tea.Cmd { return nil },
			func() tea.Cmd { return a.watch("scout") },
			func() tea.Cmd { return a.watch("") },
			func() tea.Cmd { return a.sessionCommand("clear", "") },
		} {
			loop(step)
			if err := settled(ctx, loop, func() bool { return pages() == 1 }); err != nil {
				return err
			}
			loop(func() tea.Cmd { return a.runCommand("page") })
			if err := settled(ctx, loop, func() bool { return pages() == 2 }); err != nil {
				return err
			}
			loop(func() tea.Cmd { return a.runCommand("away") })
			if err := settled(ctx, loop, func() bool { return pages() == 1 }); err != nil {
				return err
			}
		}
		return nil
	})
}
