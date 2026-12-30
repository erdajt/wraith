package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/keymap"
	"github.com/erdajt/wraith/internal/plugin"
)

func TestFullscreenDiffReturnsToTheSamePermission(t *testing.T) {
	a, _ := changing(t, "manual")
	a.Config.Clipboard = nil
	a.Config.Keymaps = []keymap.Binding{{Mode: "output.normal", Keys: "q", Action: "noop"}, {Mode: "output.normal", Keys: "<Enter>", Action: "noop"}}
	var err error
	a.keymaps, err = a.buildKeymaps(a.Config)
	if err != nil {
		t.Fatal(err)
	}
	before := "\t界 first\nlast\n"
	after := "\t界 first\n" + strings.Repeat("inserted\n", 70) + "last\n"
	file := filepath.Join(a.Directory, "notes.txt")
	if err := os.WriteFile(file, []byte(before), 0600); err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal(after)
	runWorkspace(t, a, put(a, "notes.txt", string(encoded[1:len(encoded)-1])), func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := offeredChange(ctx, loop, a); err != nil {
			return err
		}
		loop(func() tea.Cmd {
			parent := a.popup
			choose(t, parent, "view")
			a.key(tea.KeyMsg{Type: tea.KeyEnter})
			p := a.popup.Preview
			a.key(key("q"))
			if a.popup.Preview != p {
				t.Error("configured output mapping was ignored")
			}
			for _, ch := range "40j" {
				a.key(key(string(ch)))
			}
			view := a.View()
			if len(strings.Split(view, "\n")) != a.height || p.offset == 0 || p.readers[0].Offset != p.readers[1].Offset || !strings.Contains(view, "\x1b[32m") {
				t.Error("diff is not fullscreen with synchronized colored panes")
			}
			offset := p.offset
			a.key(tea.KeyMsg{Type: tea.KeyTab})
			a.View()
			if p.active != 0 || p.offset != offset {
				t.Error("switching into padding jumped the viewport")
			}
			for _, ch := range "ggVj" {
				a.key(key(string(ch)))
			}
			a.Update(tea.WindowSizeMsg{Width: 55, Height: 20})
			for _, line := range strings.Split(a.View(), "\n") {
				if ansi.StringWidth(line) != 55 {
					t.Error("narrow preview exceeds its terminal")
				}
			}
			a.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
			a.key(key("y"))
			if string(a.Prompt.Register) != before {
				t.Errorf("yank changed source text: %q", string(a.Prompt.Register))
			}
			for _, ch := range "/last" {
				a.key(key(string(ch)))
			}
			a.key(tea.KeyMsg{Type: tea.KeyEnter})
			a.View()
			if p.cursorRow() != 71 || p.offset == 0 {
				t.Error("search did not reveal the aligned source row")
			}
			for _, ch := range ":write" {
				a.key(key(string(ch)))
			}
			a.key(tea.KeyMsg{Type: tea.KeyEnter})
			if p.failure == "" || a.popup.Preview != p {
				t.Error("unknown local command escaped the viewer")
			}
			a.key(key("i"))
			a.key(key(":"))
			a.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("q"), Paste: true})
			if p.command != "" {
				t.Error("paste entered a preview command")
			}
			a.Config.Execution.Mode = "blocks"
			a.reconcileCall()
			a.key(key("q"))
			a.key(tea.KeyMsg{Type: tea.KeyEnter})
			if a.popup != parent || parent.Items[parent.Index].Value != "view" || a.offered() == nil {
				t.Error("return lost the original undecided permission")
			}
			return a.changeAction("cancel")
		})
		return nil
	})
	if data, err := os.ReadFile(file); err != nil || string(data) != before {
		t.Fatalf("preview wrote the file: %q, %v", data, err)
	}
}

func TestFullscreenPreviewCancellationCannotRestorePermission(t *testing.T) {
	for _, mode := range []string{"normal", "v", "/", ":", "reload"} {
		t.Run(mode, func(t *testing.T) {
			a, _ := changing(t, "manual")
			runWorkspace(t, a, put(a, "new.txt", "proposed"), func(ctx context.Context, loop func(func() tea.Cmd)) error {
				if err := offeredChange(ctx, loop, a); err != nil {
					return err
				}
				loop(func() tea.Cmd {
					a.changeAction("view")
					if mode == "reload" {
						if cmd := a.reloadPlugins(); cmd != nil || a.popup == nil {
							t.Error("reload replaced a preview that owns input")
						}
					} else if mode != "normal" {
						a.key(key(mode))
					}
					_, cmd := a.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
					return cmd
				})
				if err := settled(ctx, loop, func() bool { return a.popup == nil && a.made() == nil }); err != nil {
					return fmt.Errorf("%s left a permission alive: %w", mode, err)
				}
				loop(func() tea.Cmd { return a.closePreview(a.popup) })
				return nil
			})
			if a.popup != nil || a.offered() != nil {
				t.Fatal("return revived a canceled permission")
			}
			if _, err := os.Stat(filepath.Join(a.Directory, "new.txt")); !os.IsNotExist(err) {
				t.Fatalf("canceled preview changed a file: %v", err)
			}
		})
	}
}

func TestPreviewOwnsMappedInputOverAPluginBuffer(t *testing.T) {
	a := askingApp(t, gatedTools, `wraith.keymap.set("output.normal", "x", {keys="j"})
`)
	surface := surfaceFixture(t, a, true)
	window := surfaceWindowFixture(t, a, surface.ID, true)
	binding := keymap.Binding{Mode: "*", Keys: "x", Action: "noop"}
	if err := a.applySurfaceMutation(a.plugins, plugin.SurfaceMutation{Operation: "buffer.set_keymap", ID: surface.ID, Owner: surface.Owner, Lease: a.plugins.Surfaces().OwnerLease(surface.Owner), Expected: surface.Revision, Binding: &binding}); err != nil {
		t.Fatal(err)
	}
	hidden := a.windows[window].surface.reader.Buffer
	before := hidden.String()
	a.width, a.height = 100, 30
	quiet(a)
	asksAbout(t, a, "alpha")
	a.openHeld(true)
	picks(t, a, a.conversation, "view")
	r := a.popup.Preview.readers[0]
	a.key(key("x"))
	if r.Buffer.Pos == 0 || hidden.Pos != 0 {
		t.Fatal("mapped movement went to the covered plugin buffer")
	}
	a.setInputMode("insert")
	if r.Buffer.Mode != "normal" {
		t.Fatal("preview accepted insert mode")
	}
	a.setInputMode("visual")
	if r.Buffer.Mode != "visual" || a.popup == nil {
		t.Fatal("setting selection mode dismissed the preview")
	}
	notice := a.notice
	a.setInputMode("normal")
	if r.Buffer.Mode != "normal" || a.notice != notice {
		t.Fatal("setting normal mode produced an input error")
	}
	a.key(key(":"))
	if !a.popup.Preview.commandMode {
		t.Fatal("local command input went to the covered plugin buffer")
	}
	perform(a, presses(a, "ctrl+c"))
	pump(t, a, "the end of the turn", func() bool { return a.agentStopped })
	if a.popup != nil || a.taken() != nil || hidden.String() != before || hidden.Pos != 0 {
		t.Fatal("cancel did not settle the preview without changing the covered buffer")
	}
}

func TestFullscreenDiffMarksEmptyLineChanges(t *testing.T) {
	a := fixture(t)
	a.width, a.height = 100, 20
	for _, c := range []struct{ before, after, marker string }{
		{"a", "a\n", "+ "}, {"a\n", "a", "- "}, {"a\nb", "a\n\nb", "+ "},
	} {
		a.showDiff("newline", c.before, c.after)
		if !strings.Contains(ansi.Strip(a.View()), c.marker) {
			t.Fatalf("change %q to %q has no visible marker", c.before, c.after)
		}
	}
}

func TestFullscreenPreviewCloseRequiresItsCurrentMenu(t *testing.T) {
	a := fixture(t)
	a.approve(proposal{Command: "printf preview", Reason: "inspect", Continue: true})
	parent, request := a.popup, a.proposal
	a.approvalAction("view")
	original := a.popup
	a.showPreview("command-preview", "later preview", "later text")
	current := a.popup
	a.closePreview(original)
	if a.popup != current || a.proposal != request {
		t.Fatal("stale close replaced the newer preview or its request")
	}
	a.closePreview(current)
	if a.popup != original {
		t.Fatal("current close lost its exact parent")
	}
	a.closePreview(original)
	if a.popup != parent || a.proposal != request {
		t.Fatal("original close lost its exact permission")
	}
}
