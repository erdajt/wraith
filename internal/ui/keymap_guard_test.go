package ui

import (
	"errors"
	"os"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/keymap"
)

func TestPendingInsertMappingPreservesTextBeforePaste(t *testing.T) {
	a := fixture(t)
	a.Config.Keymaps = []keymap.Binding{{Mode: "prompt.insert", Keys: "jk", Action: "noop"}}
	var err error
	a.keymaps, err = a.buildKeymaps(a.Config)
	if err != nil {
		t.Fatal(err)
	}
	a.key(key("j"))
	a.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("pasted"), Paste: true})
	if got := a.Prompt.String(); got != "jpasted" {
		t.Fatalf("typed prefix lost: %q", got)
	}
}

func TestPromptSearchModeCanBeMapped(t *testing.T) {
	a := fixture(t)
	a.Config.Keymaps = []keymap.Binding{{Mode: "search", Keys: "x", Action: "noop"}}
	var err error
	a.keymaps, err = a.buildKeymaps(a.Config)
	if err != nil {
		t.Fatal(err)
	}
	a.Prompt.Key("esc", "")
	a.Prompt.Key("/", "")
	if mode := a.inputMode(); mode != "prompt.search" {
		t.Fatalf("search input has unregistrable mode %q", mode)
	}
}

func TestApprovalCannotBeReplacedByUnrelatedMappedCommand(t *testing.T) {
	a := fixture(t)
	a.Config.Keymaps = []keymap.Binding{{Mode: "*", Keys: "<F1>", Action: "command.settings"}}
	var err error
	a.keymaps, err = a.buildKeymaps(a.Config)
	if err != nil {
		t.Fatal(err)
	}
	a.proposal = &proposal{Command: "printf test", Resolved: "printf test"}
	a.popup = &menu{Kind: "approval", Title: "approve"}
	a.key(tea.KeyMsg{Type: tea.KeyF1})
	if a.popup == nil || a.popup.Kind != "approval" {
		t.Fatalf("approval overwritten by %+v with pending proposal %v", a.popup, a.proposal != nil)
	}
}

func TestBatchedKeysWaitForEditorHandoff(t *testing.T) {
	a := fixture(t)
	a.Config.Keymaps = []keymap.Binding{{Mode: "prompt.insert", Keys: "x", Action: "editor.open"}}
	var err error
	a.keymaps, err = a.buildKeymaps(a.Config)
	if err != nil {
		t.Fatal(err)
	}
	a.Prompt.Set("draft")
	cmd := a.key(key("xy"))
	if cmd == nil {
		t.Fatal("editor handoff was not scheduled")
	}
	if a.editing && a.Prompt.String() != "draft" {
		t.Fatalf("remaining batched key changed draft during queued editor handoff: %q", a.Prompt.String())
	}
}

func TestEditorQueuedSendKeepsItsOriginalInput(t *testing.T) {
	for _, state := range []string{"saved", "failed", "stale", "late input", "restored late input"} {
		t.Run(state, func(t *testing.T) {
			a := fixture(t)
			seen := modelCalls(a, func(string) string { return "done" })
			a.Config.Editor = []string{"sh", "-c", "exit 0"}
			a.Config.Keymaps = []keymap.Binding{
				{Mode: "prompt.insert", Keys: "<F1>", Action: "editor.open"},
				{Mode: "prompt.insert", Keys: "<F2>", Action: "prompt.send"},
			}
			var err error
			a.keymaps, err = a.buildKeymaps(a.Config)
			if err != nil {
				t.Fatal(err)
			}
			a.Prompt.Set("original")
			a.Prompt.Mode = "insert"
			a.dispatchKeys(queuedKeysMsg{Owner: a.keyOwner(), Mapped: true, Keys: []tea.KeyMsg{{Type: tea.KeyF1}, {Type: tea.KeyF2}}})
			if !a.editing || a.editorFile == nil || len(a.editorDeferred) != 1 {
				t.Fatal("mapped sequence did not hold send behind its editor")
			}
			file := a.editorFile
			if err := os.WriteFile(file.Path, []byte("saved edit"), 0600); err != nil {
				t.Fatal(err)
			}
			result := editedMsg{owner: a.conversation, Kind: "prompt", File: file}
			if state == "failed" {
				result.Err = errors.New("editor failed")
			}
			if state == "stale" {
				a.Prompt.Set("newer input")
			}
			_, next := a.Update(result)
			if state == "late input" || state == "restored late input" {
				a.Prompt.Set("newer input")
				a.Update(tea.WindowSizeMsg{Width: 90, Height: 28})
				if state == "restored late input" {
					a.Prompt.Set("saved edit")
				}
			}
			if next != nil {
				message := next()
				a.Update(message)
				a.Update(message)
			}
			if state == "saved" {
				drain(t, a)
				if len(seen) != 1 || len(a.Session.Messages) != 2 || a.Session.Messages[0].Content != "saved edit" {
					t.Fatal("successful editor sequence did not send exactly once")
				}
				return
			}

			want := "newer input"
			if state == "failed" {
				want = "original"
			} else if state == "restored late input" {
				want = "saved edit"
			}
			if len(seen) != 0 || a.admission != nil || len(a.Session.Messages) != 0 || a.Prompt.String() != want || len(a.editorDeferred) != 0 || a.editorOrigin != nil {
				t.Fatalf("old queued send acted on current input: %q, %s", a.Prompt.String(), a.notice)
			}
			if state == "failed" || state == "stale" {
				if data, err := os.ReadFile(file.Path); err != nil || string(data) != "saved edit" {
					t.Fatal("rejected editor result lost its recovery text")
				}
			}
		})
	}
}

func TestLegacyBindingCollisionIsDeterministic(t *testing.T) {
	a := fixture(t)
	a.Config.Keys["send"] = a.Config.Keys["editor"]
	seen := map[string]bool{}
	for i := 0; i < 100; i++ {
		r, err := a.buildKeymaps(a.Config)
		if err != nil {
			return
		}
		seen[r.Lookup("prompt.insert", []string{a.Config.Keys["editor"]}).Action] = true
	}
	if len(seen) > 1 {
		t.Fatalf("same configured chord selects different actions across reloads: %v", seen)
	}
}

func TestUnmatchedLeaderPrefixRetainsDefaultBinding(t *testing.T) {
	a := fixture(t)
	a.Prompt.Mode = "normal"
	a.Config.Keymaps = []keymap.Binding{{Mode: "prompt.normal", Keys: "<Space>sa", Action: "command.settings.appearance"}}
	var err error
	a.keymaps, err = a.buildKeymaps(a.Config)
	if err != nil {
		t.Fatal(err)
	}
	a.key(key(" ca"))
	if a.popup == nil || a.popup.Kind != "archives" {
		t.Fatalf("default leader binding lost after custom prefix: %+v", a.popup)
	}
}
