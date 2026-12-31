package ui

import (
	"os"
	"slices"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/editor"
	"github.com/erdajt/wraith/internal/keymap"
	"github.com/erdajt/wraith/internal/session"
)

func TestFilteredPinRemovalUsesOriginalIndex(t *testing.T) {
	a := fixture(t)
	a.Session.Pins = []string{"first", "needle", "last"}
	a.memoryCommand("pins", "")
	a.key(key("/"))
	a.key(key("needle"))
	a.key(tea.KeyMsg{Type: tea.KeyEnter})
	a.key(key("d"))

	if len(a.Session.Pins) != 2 || a.Session.Pins[1] != "last" {
		t.Fatal("wrong pin removed")
	}

	saved, err := a.Store.Load(a.Session.ID)
	if err != nil || len(saved.Pins) != 2 {
		t.Fatal("pin removal not saved")
	}
}

func TestSavedPinEditPreservesOtherPins(t *testing.T) {
	a := fixture(t)
	a.Session.Pins = []string{"first", "old"}
	f, err := editor.Prepare(a.Paths.Cache, ".md", "old")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.Path, []byte("exact revised fact\n"), 0600); err != nil {
		t.Fatal(err)
	}

	saves(t, a, editedMsg{Kind: "pin", Index: 1, File: f})

	if a.Session.Pins[0] != "first" || a.Session.Pins[1] != "exact revised fact" || a.popup.Kind != "pins" {
		t.Fatal("pin edit failed")
	}
}

// TestAKeyPinsTheSelection of the conversation, the mouse or the draft, with private values left as references.
func TestAKeyPinsTheSelection(t *testing.T) {
	message := []session.Message{{Role: "assistant", Content: "alpha beta\n```sh\nping wraith::TARGET\n```"}}
	row := func(a *App, text string) int {
		return slices.IndexFunc(a.transcript(a.chatWidth()), func(line rendered) bool {
			return strings.Contains(ansi.Strip(line.Text), text)
		})
	}
	for name, test := range map[string]struct {
		selects func(a *App)
		pin     string
	}{
		"words": {func(a *App) { a.chatCursor, a.chatColumn = row(a, "alpha"), 0; a.key(key("v4l")) }, "alpha"},
		"block": {func(a *App) { a.chatCursor, a.chatColumn = row(a, "ping"), 4; a.key(key("vl")) }, "ping wraith::TARGET"},
		"mouse": {func(a *App) {
			a.Config.Appearance.MouseAutoCopy = false
			a.Update(mouseDrag(t, a, nativeRowPointer(t, a, "body", 0), 4))
		}, "lpha"},
		"draft": {func(a *App) {
			a.focus = "prompt"
			a.Prompt.Set("one\ntwo\nthree")
			a.key(tea.KeyMsg{Type: tea.KeyEsc})
			a.key(key("kVk"))
		}, "one\ntwo"},
		"nothing": {func(a *App) { a.chatCursor = row(a, "alpha") }, ""},
		"too much": {func(a *App) {
			a.focus = "prompt"
			a.Prompt.Set(strings.Repeat("x", 64<<10+1))
			a.key(tea.KeyMsg{Type: tea.KeyEsc})
			a.key(key("V"))
		}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			a := fixture(t)
			a.width, a.height, a.focus = 90, 30, "chat"
			private(a, "TARGET=lab.example")
			a.popup = nil
			for _, mode := range []string{"chat.normal", "chat.visual", "prompt.visual"} {
				a.Config.Keymaps = append(a.Config.Keymaps, keymap.Binding{Mode: mode, Keys: "<F1>", Action: "selection.pin"})
			}
			var err error
			if a.keymaps, err = a.buildKeymaps(a.Config); err != nil {
				t.Fatal(err)
			}
			a.Session.Messages = message

			test.selects(a)
			register := string(a.Prompt.Register)
			a.Update(tea.KeyMsg{Type: tea.KeyF1})
			if test.pin == "" {
				if len(a.Session.Pins) != 0 || a.notice != "nothing selected" && a.notice != "pin exceeds 64 kib" {
					t.Fatalf("pinned %q: %s", a.Session.Pins, a.notice)
				}
				return
			}
			saved, err := a.Store.Load(a.Session.ID)
			if err != nil || len(saved.Pins) != 1 || saved.Pins[0] != test.pin {
				t.Fatalf("pinned %q, %v: %s", saved.Pins, err, a.notice)
			}
			if a.visualMode != "" || a.Prompt.Mode == "visual-line" || a.mouseSelection != nil {
				t.Fatal("the selection is still there")
			}
			if string(a.Prompt.Register) != register {
				t.Fatal("the selection was copied")
			}
		})
	}
}
