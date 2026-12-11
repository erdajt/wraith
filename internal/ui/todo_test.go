package ui

import (
	"context"
	"errors"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

// TestTheShippedTaskListIsWrittenByTheAssistantAndChangedByTheUser has the assistant write its list through the
// tasks package, draws the list as one line above the prompt, lets the user open it and mark an item, and shows
// the assistant the list as it then stands with its next request.
func TestTheShippedTaskListIsWrittenByTheAssistantAndChangedByTheUser(t *testing.T) {
	a := jobsPageApp(t, `{ page = false }`)
	a.Config.Execution.Mode = "manual"
	a.Config = a.Config.WithModelContext(a.Session.Model, 1<<17)
	seen := modelCalls(a, func(string) string { return "noted" })

	var text, row, line, page, after string
	runWorkspace(t, a, a.announceReady(), func(ctx context.Context, loop func(func() tea.Cmd)) (err error) {
		if err = settled(ctx, loop, func() bool { return offered(a, "todo_write") }); err != nil {
			return err
		}
		text, row, err = asked(ctx, loop, a, "todo_write", `{"items":[{"text":"parse the pattern","state":"done"},{"text":"build the automaton","state":"in_progress"},{"text":"match the input","state":"pending"}]}`)
		if err != nil {
			return err
		}
		above := func() string {
			for _, shown := range strings.Split(ansi.Strip(a.View()), "\n") {
				if strings.Contains(shown, "▸ ") {
					return strings.TrimSpace(shown)
				}
			}
			return ""
		}
		if err = settled(ctx, loop, func() bool { line = above(); return line != "" }); err != nil {
			return err
		}

		loop(func() tea.Cmd { return a.runCommand("todo") })
		if err = settled(ctx, loop, func() bool { page = readerText(a); return strings.Contains(page, "match the input") }); err != nil {
			return err
		}
		loop(func() tea.Cmd { return a.key(key("j")) })
		loop(func() tea.Cmd { return a.key(key("x")) })
		if err = settled(ctx, loop, func() bool { after = readerText(a); return strings.Contains(after, "✓ build the automaton") }); err != nil {
			return err
		}
		loop(func() tea.Cmd { return a.key(key("q")) })
		loop(func() tea.Cmd { return a.runCommand("todo add write the tests") })
		if err = settled(ctx, loop, func() bool { line = above(); return strings.Contains(line, "2/4") }); err != nil {
			return err
		}

		loop(func() tea.Cmd {
			a.Prompt.Set("go on")
			return a.submit()
		})
		if err = sent(ctx, seen, "go on\n\n<wraith-notification>\nautomated event from wraith; the user did not write this.\ntask list of this conversation, as it stands now. you replace it with todo_write; the user sees it and can change it.\nthe user changed the list after you last wrote it. work from it as it stands now.\n1. [done] parse the pattern\n2. [done] build the automaton\n3. [pending] match the input\n4. [pending] write the tests\n</wraith-notification>"); err != nil {
			return err
		}
		if err = settled(ctx, loop, func() bool { return !a.busy && a.call == nil }); err != nil {
			return err
		}
		if _, _, err = asked(ctx, loop, a, "todo_write", `{"items":[{"text":"parse the pattern","state":"completed"}]}`); err != nil {
			return err
		}
		for {
			select {
			case all := <-seen:
				if strings.Contains(all, "task list saved: 1 of 1 done. every item is done.") {
					if strings.Contains(all, "task list of this conversation") {
						return errors.New("a list with nothing left to do was sent with the request")
					}
					return nil
				}
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	})

	if !strings.Contains(text, "task list saved: 1 of 3 done. active: build the automaton") || row != "tasks 1/3 · build the automaton" {
		t.Fatalf("what the assistant read, and its row:\n%s\n%s", text, row)
	}
	if !strings.HasPrefix(page, "✓ parse the pattern\n● build the automaton\n○ match the input") || !strings.Contains(page, "x done/pending") {
		t.Fatalf("the page does not list the items with their keys:\n%s", page)
	}
	if line != "▸ next: match the input · 2/4 · alt+t" {
		t.Fatalf("the line above the prompt reads %q", line)
	}
}
