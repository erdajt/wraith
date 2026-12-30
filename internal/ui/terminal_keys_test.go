package ui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

const shellProbe = `
wraith.commands.create("probe", function()
	local shell = wraith.terminals.open({ name = "probe", command = { "/bin/cat", "-v" } })
	wraith.buffers.set_keymap(shell, "terminal", "<C-a>", function() wraith.notify("short") end, "short")
	wraith.buffers.set_keymap(shell, "terminal", "<C-a>b", function() wraith.notify("long") end, "long")
	wraith.windows.open(shell, { kind = "float", position = "center", width_ratio = 0.7, height_ratio = 0.6, focus = true })
	wraith.terminals.send(shell, "sent\n")
end)`

// TestAShellTakesInputFromTheCallbackThatOpensItAndRunsAShortMapping covers a shell written to as it is opened,
// a mapping that is also the start of a longer one, and a paste that follows a key the program already has.
func TestAShellTakesInputFromTheCallbackThatOpensItAndRunsAShortMapping(t *testing.T) {
	a := pluginFixture(t, shellProbe)
	a.width, a.height = 120, 40
	t.Cleanup(func() { a.Close() })
	l := loopOver(t, a)
	l.run(a.runCommand("probe"))
	l.until("the input sent with the opening", func() bool {
		return l.shell() != nil && strings.Count(terminalText(l.shell().Screen), "sent") == 2
	})
	shell := l.shell()

	l.step(tea.KeyMsg{Type: tea.KeyCtrlA})
	if len(a.keyPending) != 1 {
		t.Fatalf("the short mapping did not wait for the longer one: %q", a.notice)
	}
	l.run(a.keymapTimeout(a.keySerial))
	l.until("the short mapping", func() bool { return a.notice == "short" })

	l.step(tea.KeyMsg{Type: tea.KeyCtrlA})
	l.step(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("pasted"), Paste: true})
	l.step(tea.KeyMsg{Type: tea.KeyEnter})
	l.until("the pasted text", func() bool { return strings.Contains(terminalText(shell.Screen), "pasted") })
	if text := terminalText(shell.Screen); strings.Contains(text, "^A^A^A") {
		t.Fatalf("the key before the paste reached the program twice: %q", text)
	}
}

// TestAShellIsRestartedBehindADialog lets an extension restart or write to its shell while a dialog has the keys.
func TestAShellIsRestartedBehindADialog(t *testing.T) {
	a := fixture(t)
	a.popup = &menu{Kind: "settings"}
	for _, name := range []string{"terminal.restart", "terminal.send"} {
		if !a.actionAllowed(name) {
			t.Fatalf("%s waits for the dialog: %q", name, a.notice)
		}
	}
	if a.actionAllowed("terminal.share") {
		t.Fatal("a share went past the dialog")
	}
}

// TestAWindowOfAPackageMayUseTheKeyThatCancels while it has the keyboard, and a shell may not.
func TestAWindowOfAPackageMayUseTheKeyThatCancels(t *testing.T) {
	a := pluginFixture(t, `
wraith.commands.create("list", function()
	local list = wraith.buffers.create({ name = "list", lines = { "one" } })
	wraith.buffers.set_keymap(list, "buffer.normal", "<C-c>", function() wraith.notify("the list stopped") end)
	wraith.windows.open(list, { kind = "float", position = "center", width_ratio = 0.5, height_ratio = 0.5, focus = true })
end, "show the list")
wraith.commands.create("shell", function()
	local shell = wraith.terminals.open({ name = "scratch" })
	wraith.buffers.set_keymap(shell, "terminal", "<C-c>", function() wraith.notify("the shell was asked") end)
	wraith.windows.open(shell, { kind = "float", position = "center", width_ratio = 0.5, height_ratio = 0.5, focus = true })
end, "show the shell")
`)
	a.width, a.height = 120, 40
	a.Config.Shell = []string{"/bin/sh"}
	t.Cleanup(func() { a.Close() })
	l := loopOver(t, a)

	l.run(a.runCommand("list"))
	l.until("the list", func() bool { return a.inputMode() == "buffer.normal" })
	l.step(tea.KeyMsg{Type: tea.KeyCtrlC})
	l.until("the list's own key", func() bool { return a.notice == "the list stopped" })

	l.run(a.runCommand("shell"))
	l.until("the shell", func() bool { return l.shell() != nil && strings.Contains(terminalText(l.shell().Screen), "$") })
	l.keys("stty -isig; echo sta''rted; cat -v")
	l.step(tea.KeyMsg{Type: tea.KeyEnter})
	l.until("a program", func() bool { return strings.Contains(terminalText(l.shell().Screen), "\nstarted") })
	l.step(tea.KeyMsg{Type: tea.KeyCtrlC})
	l.step(tea.KeyMsg{Type: tea.KeyEnter})
	l.until("the key in the program", func() bool { return strings.Contains(terminalText(l.shell().Screen), "\n^C\n^C") })
	if a.notice == "the shell was asked" {
		t.Fatal("a package took the key that interrupts a program")
	}
}
