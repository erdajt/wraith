package ui

import (
	"context"
	"fmt"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/session"
)

// TestOnlySuggestedCommandsAreBlocks offers shell fences the assistant wrote, and leaves example output,
// other source and anything the user pasted as code to read.
func TestOnlySuggestedCommandsAreBlocks(t *testing.T) {
	a := fixture(t)
	a.focus = "chat"
	a.Session.Messages = []session.Message{
		{Role: "user", Content: "what does this do?\n```sh\nrm -rf build\n```"},
		{Role: "assistant", Content: "the file holds:\n```\nhello\nhello\n```\nas json:\n```json\n{\"a\":1}\n```\nto list it:\n```sh\nls -la\n```\nor:\n```bash\nstat hi\n```"},
	}
	text := shown(a)
	for _, want := range []string{"╭─ sh\n│ rm -rf build", "╭─\n│ hello", "╭─ json\n", "╭─ sh · block 1 · enter opens\n│ ls -la", "╭─ bash · block 2 · enter opens\n│ stat hi"} {
		if !strings.Contains(text, want) {
			t.Fatalf("the transcript lacks %q:\n%s", want, text)
		}
	}
	if strings.Count(text, "enter opens") != 2 {
		t.Fatalf("something that is not a suggested command is offered as a block:\n%s", text)
	}

	listed := func() (rows []string, here int) {
		for _, entry := range suggested(a) {
			block := entry.(map[string]any)
			rows = append(rows, fmt.Sprintf("%v · %v · %v", block["number"], block["language"], block["first"]))
			if block["selected"] == true {
				here++
			}
		}
		return rows, here
	}
	a.selected = 1
	rows, here := listed()
	if strings.Join(rows, "|") != "1 · sh · ls -la|2 · bash · stat hi" || here != 2 {
		t.Fatalf("the suggested commands are not exactly the ones listed: %v, %d of the selected response", rows, here)
	}
	id := suggested(a)[1].(map[string]any)["id"].(string)
	if block, found := a.fence(id); !found || strings.TrimSpace(block.Text) != "stat hi" {
		t.Fatalf("a listed block is another fence: %q", block.Text)
	}

	a.Session.Messages[1].Content = "the file holds:\n```\nhello\n```"
	if rows, _ := listed(); len(rows) != 0 {
		t.Fatalf("example output was offered to run: %v", rows)
	}
	if _, found := a.fence(id); found {
		t.Fatal("a fence that is gone is still found")
	}
}

// TestCommandTitleNamesTheStepInTheDialogAndOnItsRow carries the assistant's title for a command from the request
// to the question, the job and the row that says how it ended.
func TestCommandTitleNamesTheStepInTheDialogAndOnItsRow(t *testing.T) {
	a, _ := commanding(t, "manual", "", "")
	a.width, a.focus = 120, "chat"
	cmd, _ := makes(a, "request_command", requesting("printf hello", `,"title":"verify the file"`))
	asked := ""
	runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := settled(ctx, loop, func() bool { return a.asking() != nil }); err != nil {
			return err
		}
		loop(func() tea.Cmd { asked = ansi.Strip(a.View()); return presses(a, "enter") })
		return settled(ctx, loop, func() bool { return rested(a) && len(records(t, a)) == 1 })
	})
	if !strings.Contains(asked, "verify the file") || records(t, a)[0].Title != "verify the file" {
		t.Fatalf("the question does not say what the step is for:\n%s", asked)
	}
	if text := shown(a); !strings.Contains(text, "looking\n  ⎿ verify the file · printf hello · exit 0 · +1 line\n\nnoted") {
		t.Fatalf("the row does not name the step by its title:\n%s", text)
	}
}

// suggested lists the commands among the code blocks on screen.
func suggested(a *App) (items []any) {
	for _, item := range a.fences() {
		if item.(map[string]any)["number"] != nil {
			items = append(items, item)
		}
	}
	return items
}
