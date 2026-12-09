package ui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

// colonLine opens the command line from normal mode and types text on it.
func colonLine(a *App, text string) {
	a.key(tea.KeyMsg{Type: tea.KeyEsc})
	a.key(key(":"))
	for _, r := range text {
		a.key(key(string(r)))
	}
}

// TestColonLineSuggestsCommands covers the suggestion list while a command name is typed after a colon.
func TestColonLineSuggestsCommands(t *testing.T) {
	a := fixture(t)
	colonLine(a, "")
	if choices, _, visible := a.completions(); !visible || len(choices) < len(commandSpecs) || !strings.Contains(a.View(), ":archives") {
		t.Fatal("an empty colon line did not list the commands")
	}

	colonLine(a, "mo")
	if choices, index, visible := a.completions(); !visible || len(choices) != 2 || index != 0 || !strings.Contains(a.View(), ":model") {
		t.Fatalf("matching commands were not suggested: %v", choices)
	}
	a.key(tea.KeyMsg{Type: tea.KeyDown})
	a.key(tea.KeyMsg{Type: tea.KeyEnter})
	if a.popup == nil || a.popup.Kind != "models-loading" || a.commandMode || a.command != "" {
		t.Fatalf("enter did not run the selected suggestion: %q", a.notice)
	}
	a.popup = nil

	colonLine(a, "rem")
	a.key(tea.KeyMsg{Type: tea.KeyTab})
	if a.command != "remember " || !a.commandMode {
		t.Fatalf("tab did not complete the command name: %q", a.command)
	}
	if _, _, visible := a.completions(); visible {
		t.Fatal("suggestions stayed open over an argument")
	}
	for _, r := range "keep exact hostnames" {
		a.key(key(string(r)))
	}
	a.key(tea.KeyMsg{Type: tea.KeyEnter})
	if !strings.Contains(a.Instructions, "keep exact hostnames") || a.commandMode {
		t.Fatal("completed command did not run with its argument")
	}

	colonLine(a, "sett")
	a.key(tea.KeyMsg{Type: tea.KeyTab})
	if a.command != "settings." {
		t.Fatalf("tab did not open the subcommands: %q", a.command)
	}
	if choices, _, visible := a.completions(); !visible || len(choices) != len(subcommands["settings"]) {
		t.Fatal("subcommands were not suggested")
	}
	a.key(tea.KeyMsg{Type: tea.KeyEsc})
	if _, _, visible := a.completions(); visible || a.commandMode {
		t.Fatal("escape did not close the colon line and its suggestions")
	}
}

// TestColonLineKeepsExactAndEmptyInput keeps vim-style names and an empty line from running a longer suggestion.
func TestColonLineKeepsExactAndEmptyInput(t *testing.T) {
	a := fixture(t)
	colonLine(a, "")
	a.key(tea.KeyMsg{Type: tea.KeyEnter})
	if a.popup != nil || a.editing || len(a.Session.Messages) != 0 {
		t.Fatalf("an empty colon line ran a suggestion: %s", a.notice)
	}

	colonLine(a, "h")
	if choices, _, _ := a.completions(); len(choices) < 2 || choices[0].Name != "h" {
		t.Fatalf("exact name is not the first suggestion: %v", choices)
	}
	a.key(tea.KeyMsg{Type: tea.KeyEnter})
	if a.popup == nil || a.popup.Kind != "help" {
		t.Fatalf("exact name ran a longer command: %s", a.notice)
	}
	a.popup = nil

	colonLine(a, "missing")
	if !strings.Contains(a.View(), "no matching commands") {
		t.Fatal("unknown name did not say so")
	}
	a.key(tea.KeyMsg{Type: tea.KeyEnter})
	if a.notice != "unknown command · /help" {
		t.Fatalf("unknown name was not reported: %s", a.notice)
	}

	a.key(tea.KeyMsg{Type: tea.KeyEsc})
	if _, _, visible := a.completions(); visible || a.commandMode {
		t.Fatal("suggestions outlived the colon line")
	}
}

// TestCommandSuggestionsAreAStripAboveThePrompt keeps the list to five borderless rows around the selection.
func TestCommandSuggestionsAreAStripAboveThePrompt(t *testing.T) {
	a := fixture(t)
	a.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	a.Prompt.Set("/")
	rows := a.completionFrame()
	text := ansi.Strip(strings.Join(rows, "\n"))
	if len(rows) != 5 || strings.ContainsAny(text, "╭│╰") || !strings.Contains(text, "› /?") || !strings.Contains(text, "  1/") {
		t.Fatalf("the suggestions are not a five-row strip that names the position:\n%s", text)
	}
	a.Prompt.Set("/sett")
	if rows = a.completionFrame(); len(rows) != 1 || strings.Contains(ansi.Strip(rows[0]), "1/1") {
		t.Fatalf("a single match did not draw as one plain row: %q", rows)
	}
}
