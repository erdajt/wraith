package ui

import (
	"context"
	"os"
	"path/filepath"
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
	var listed, chosen, here, viewed string
	runWorkspace(t, a, ready, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := settled(ctx, loop, func() bool { return offered(a, "send_message") && offered(a, "task_output") }); err != nil {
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
		if err := settled(ctx, loop, shown("code block · esc returns")); err != nil {
			return err
		}
		loop(func() tea.Cmd {
			viewed = ansi.Strip(a.View())
			return a.key(tea.KeyMsg{Type: tea.KeyEsc})
		})
		if err := settled(ctx, loop, func() bool { return !shown("code block")() }); err != nil {
			return err
		}
		loop(func() tea.Cmd {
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
	if !strings.Contains(viewed, "│printf two") || strings.Contains(viewed, "│printf one") {
		t.Fatalf("a block named by its number opened another:\n%s", viewed)
	}
	if !strings.Contains(here, "1 · sh · printf one") {
		t.Fatalf("enter on a response did not offer its commands:\n%s", here)
	}
}

// blockStep is one key or command of the user and what the workspace shows once it is done.
type blockStep struct {
	does func() tea.Cmd
	done func() bool
}

// blockWorkspace has an answer with four blocks. opens edits one of them with an editor that saves the text given, and
// walk goes through the steps in a real program.
func blockWorkspace(t *testing.T) (a *App, screen func(string) func() bool, opens func(int, string) func() tea.Cmd, walk func(...blockStep)) {
	t.Helper()
	a = pluginFixture(t, `wraith.plugins.load("rift") wraith.plugins.load("rune") wraith.plugins.load("wraith.tasks", { tools = false, strip = false }, { name = "tasks" })`,
		shippedRoot(t, "rift", "WRAITH_RIFT_SOURCE", "rift"), shippedRoot(t, "rune", "WRAITH_RUNE_SOURCE", "rune"), shippedRoot(t, "tasks", "WRAITH_TASKS_SOURCE", "wraith.tasks"))
	a.Update(tea.WindowSizeMsg{Width: 140, Height: 44})
	a.Config.Shell = []string{"/bin/sh"}
	a.Session.Messages = []session.Message{
		{Role: "user", Content: "look around"},
		{Role: "assistant", Content: "try:\n```sh\nprintf one\n```\n```bash\nprintf two\n\tprintf \x1bthree " + strings.Repeat("x", 70000) + "\n```\n```python\nprint(1)\n```\n```toml\na = 1\n```"},
	}
	screen = func(text string) func() bool {
		return func() bool { return strings.Contains(ansi.Strip(a.View()), text) }
	}
	opens = func(block int, saves string) func() tea.Cmd {
		return func() tea.Cmd {
			a.Config.Editor, a.focus = writes(saves), "chat"
			for row, line := range a.transcript(a.chatWidth()) {
				if line.Block == block {
					a.chatCursor = row
				}
			}
			return a.key(tea.KeyMsg{Type: tea.KeyEnter})
		}
	}
	reached := 0
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("step %d: %q\n%s", reached, a.notice, ansi.Strip(a.View()))
		}
	})
	walk = func(steps ...blockStep) {
		t.Helper()
		runWorkspace(t, a, nil, func(ctx context.Context, loop func(func() tea.Cmd)) error {
			for i, step := range steps {
				reached = i
				loop(step.does)
				if err := settled(ctx, loop, step.done); err != nil {
					return err
				}
			}
			return nil
		}, strings.NewReader(""))
	}
	return a, screen, opens, walk
}

// TestRuneEditsRunsAndShowsABlock with the user's editor, as their own command and in a window. what they save waits in
// a shell of rift's.
func TestRuneEditsRunsAndShowsABlock(t *testing.T) {
	a, screen, opens, walk := blockWorkspace(t)
	escape := tea.KeyMsg{Type: tea.KeyEsc}
	walk(
		blockStep{func() tea.Cmd { return a.runCommand("blocks view 2") }, func() bool {
			return strings.HasPrefix(readerText(a), "printf two\n\tprintf three xxx") && strings.HasSuffix(readerText(a), "x…")
		}},
		blockStep{func() tea.Cmd { return a.key(escape) }, func() bool { return !screen("esc returns")() }},
		blockStep{func() tea.Cmd { return a.runCommand("blocks run edit") }, func() bool { return strings.HasPrefix(a.notice, "usage: /blocks") }},
		blockStep{func() tea.Cmd { return a.runCommand("blocks run 1") }, func() bool {
			return strings.HasSuffix(readerText(a), "\n\none") && strings.Contains(readerText(a), "status: completed")
		}},
		blockStep{func() tea.Cmd { return a.key(key("q")) }, func() bool { return readerText(a) == "" }},
		blockStep{opens(1, "printf two edited"), screen("│printf two edited")},
		blockStep{func() tea.Cmd { return nil }, func() bool { return a.inputMode() == "buffer.normal" }},
		blockStep{func() tea.Cmd { a.Config.Editor = writes(""); return a.key(key("e")) }, func() bool { return a.notice == "editor closed without saving" }},
		blockStep{func() tea.Cmd { a.Config.Editor = writes(" "); return a.key(key("e")) }, func() bool { return a.notice == "an empty command is not staged" }},
		blockStep{func() tea.Cmd { a.Config.Editor = writes("printf edited twice"); return a.key(key("e")) }, screen("│printf edited twice")},
		blockStep{func() tea.Cmd { return nil }, func() bool { return a.inputMode() == "buffer.normal" }},
		blockStep{func() tea.Cmd { return a.key(escape) }, func() bool { return a.notice == "staged command dismissed" }},
		blockStep{func() tea.Cmd { return a.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'e'}, Alt: true}) }, func() bool { return !screen("scratch shell")() }},
	)
	if ran := records(t, a); len(ran) != 1 || strings.TrimSpace(ran[0].Command) != "printf one" {
		t.Fatalf("%+v", ran)
	}
}

// TestRuneStagesAScriptAsTheLineThatRunsItsFile and says why a block that cannot be one is not staged.
func TestRuneStagesAScriptAsTheLineThatRunsItsFile(t *testing.T) {
	a, screen, opens, walk := blockWorkspace(t)
	var script string
	walk(
		blockStep{opens(2, "print(2)"), screen("│python3 ")},
		blockStep{func() tea.Cmd { return nil }, func() bool { return a.inputMode() == "buffer.normal" }},
		blockStep{func() tea.Cmd { a.Config.Editor, a.notice = writes("print(3)"), ""; return a.key(key("e")) }, func() bool {
			saved, _ := filepath.Glob(filepath.Join(a.Paths.Data, "snippets", "*.py"))
			if len(saved) == 1 {
				data, _ := os.ReadFile(saved[0])
				script = string(data)
			}
			return strings.TrimSpace(script) == "print(3)" && strings.Contains(a.notice, "cannot tell whether")
		}},
		blockStep{func() tea.Cmd { return nil }, func() bool { return a.inputMode() == "buffer.normal" }},
		blockStep{func() tea.Cmd { return a.key(tea.KeyMsg{Type: tea.KeyEsc}) }, func() bool { return a.notice == "staged command dismissed" }},
		blockStep{func() tea.Cmd { return a.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'e'}, Alt: true}) }, func() bool { return !screen("scratch shell")() }},
		blockStep{opens(2, ""), func() bool { return a.notice == "editor closed without saving" }},
		blockStep{opens(2, " "), func() bool { return a.notice == "an empty block is not staged" }},
		blockStep{opens(2, "print('wraith::TARGET')"), func() bool { return strings.Contains(a.notice, "filled in on a command line only") }},
		blockStep{opens(3, "a = 2"), func() bool { return strings.Contains(a.notice, "no interpreter is known for toml") }},
	)
}

// TestRuneDoesOneThingWithoutAskingWhereToldTo and keeps an edited block when no package has a shell for it.
func TestRuneDoesOneThingWithoutAskingWhereToldTo(t *testing.T) {
	a := pluginFixture(t, `wraith.plugins.load("rune", { action = "edit" })`, shippedRoot(t, "rune", "WRAITH_RUNE_SOURCE", "rune"))
	if told := strings.Join(a.systemPrompt().Sections, "\n"); !strings.Contains(told, "you suggest in an sh fence") {
		t.Fatalf("the assistant is not told what is offered: %q", told)
	}
	a.Session.Messages = []session.Message{{Role: "assistant", Content: "it prints:\n```\none\n```"}}
	a.Config.Editor = writes("printf two")
	runWorkspace(t, a, a.runCommand("blocks"), func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := settled(ctx, loop, func() bool { return a.notice == "the assistant has suggested no command" }); err != nil {
			return err
		}
		loop(func() tea.Cmd {
			a.Session.Messages[0].Content += "\ntry:\n```sh\nprintf one\n```"
			return a.runCommand("blocks")
		})
		return settled(ctx, loop, func() bool { return strings.HasSuffix(a.notice, "no package offers a shell to stage it in") })
	}, strings.NewReader(""))
	saved, _ := filepath.Glob(filepath.Join(a.Paths.Data, "snippets", "*.sh"))
	if len(saved) != 1 || !strings.Contains(a.notice, saved[0]) {
		t.Fatalf("%q names none of %v", a.notice, saved)
	}
	if text, err := os.ReadFile(saved[0]); err != nil || string(text) != "printf two\n" {
		t.Fatalf("%q: %v", text, err)
	}
}
