package ui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/keymap"
	"github.com/erdajt/wraith/internal/plugin"
)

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
	a.packageQuestion(&packageDialog{runtime: a.plugins, spec: plugin.Dialog{Title: "run it", Items: []plugin.DialogItem{{ID: "run", Label: "run"}}}}).open()
	parent := a.popup
	a.showPreview("question-preview", "the command", "printf preview")
	original := a.popup
	a.showPreview("question-preview", "later preview", "later text")
	current := a.popup
	a.closePreview(original)
	if a.popup != current {
		t.Fatal("stale close replaced the newer preview or its request")
	}
	a.closePreview(current)
	if a.popup != original {
		t.Fatal("current close lost its exact parent")
	}
	a.closePreview(original)
	if a.popup != parent {
		t.Fatal("original close lost its exact permission")
	}
}
