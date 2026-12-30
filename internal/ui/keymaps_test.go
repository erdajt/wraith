package ui

import (
	"context"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/keymap"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/terminal"
)

func TestMappingsConsumeChordsAndPreserveVimCounts(t *testing.T) {
	a := fixture(t)
	a.width, a.height, a.focus = 120, 40, "chat"
	a.Session.Messages = []session.Message{{Role: "assistant", Content: "one\ntwo\nthree\nfour\nfive"}}
	a.Config.Keymaps = []keymap.Binding{{Mode: "chat.normal", Keys: "j", Input: "j"}, {Mode: "chat.normal", Keys: "s", Action: "window.split_vertical"}, {Mode: "chat.normal", Keys: "<C-h>", Action: "window.left"}}
	var err error
	a.keymaps, err = a.buildKeymaps(a.Config)
	if err != nil {
		t.Fatal(err)
	}
	a.ensureChatCursor()
	a.chatCursor, a.offset = 0, 0
	a.key(key("2j"))
	if len(a.windows) != 1 || a.chatCursor != 2 {
		t.Fatal("normal mapping intercepted a counted vim motion")
	}
	a.key(key("s"))
	if len(a.windows) != 2 {
		t.Fatal("normal mapping did not run")
	}
	a.key(tea.KeyMsg{Type: tea.KeyCtrlH})
	if a.windowID != 1 {
		t.Fatal("control navigation remap did not focus left")
	}
}

func TestAmbiguousMappingTimeoutAndFailedPrefixReplayOnce(t *testing.T) {
	a := fixture(t)
	a.Config.Keymaps = []keymap.Binding{{Mode: "prompt.insert", Keys: "ab", Action: "command.help"}, {Mode: "prompt.insert", Keys: "x", Action: "command.settings"}, {Mode: "prompt.insert", Keys: "xy", Action: "command.help"}}
	var err error
	a.keymaps, err = a.buildKeymaps(a.Config)
	if err != nil {
		t.Fatal(err)
	}
	a.key(key("a"))
	a.key(key("c"))
	if a.Prompt.String() != "ac" {
		t.Fatalf("failed prefix replayed incorrectly: %q", a.Prompt.String())
	}
	a.keymapTimeout(a.keySerial)
	if a.Prompt.String() != "ac" {
		t.Fatal("stale timer replayed keys twice")
	}
	a.key(key("a"))
	a.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("pasted"), Paste: true})
	if a.Prompt.String() != "acapasted" {
		t.Fatalf("paste lost a pending prefix: %q", a.Prompt.String())
	}
	a.key(key("x"))
	if a.popup != nil {
		t.Fatal("ambiguous exact match ran before timeout")
	}
	a.keymapTimeout(a.keySerial)
	if a.popup == nil || a.popup.Kind != "settings" {
		t.Fatal("timeout did not run exact action")
	}
}

func TestPendingMappingCannotCrossFocusOrInterceptTerminalInput(t *testing.T) {
	a := fixture(t)
	a.focus = "chat"
	a.key(tea.KeyMsg{Type: tea.KeyCtrlW})
	a.focus = "prompt"
	a.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("draft"), Paste: true})
	a.keymapTimeout(a.keySerial)
	if a.Prompt.String() != "draft" || len(a.keyPending) != 0 {
		t.Fatal("pending chord entered another buffer")
	}
	shellFixture(a, "scratch", terminal.NewScreen(20, 6, 0))
	a.key(tea.KeyMsg{Type: tea.KeyCtrlW})
	if len(a.keyPending) != 0 {
		t.Fatal("chat mapping delayed raw terminal input")
	}
	dropShells(a)
	a.focus = "chat"
	a.key(tea.KeyMsg{Type: tea.KeyCtrlW})
	a.key(tea.KeyMsg{Type: tea.KeyEsc})
	a.keymapTimeout(a.keySerial)
	if len(a.keyPending) != 0 || len(a.windows) != 1 {
		t.Fatal("escape did not cancel chord")
	}
}

// TestAKeyNamesTheCommandItMisses instead of keeping wraith from starting, and works once a package has it.
func TestAKeyNamesTheCommandItMisses(t *testing.T) {
	a := pluginFixture(t, `
package.preload.shells = function() return { setup = function()
 wraith.commands.create("shell", function() wraith.notify("a shell") end)
end } end
wraith.keymap.set("chat.normal", "s", "command.shell")
wraith.commands.create("load", function() wraith.plugins.load("shells") end)`)
	a.focus = "chat"
	a.key(key("s"))
	if a.notice != "unknown command /shell · no loaded package has it" {
		t.Fatalf("%q", a.notice)
	}
	runWorkspace(t, a, nil, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		loop(func() tea.Cmd { return a.runCommand("load") })
		if err := settled(ctx, loop, func() bool { _, there := a.pluginManifest.LookupCommand("shell"); return there }); err != nil {
			return err
		}
		loop(func() tea.Cmd { return a.key(key("s")) })
		return settled(ctx, loop, func() bool { return a.notice == "a shell" })
	})
}

// TestAMappingReleasedByAnEventIsGone though no key and no command of the user's led there.
func TestAMappingReleasedByAnEventIsGone(t *testing.T) {
	a := pluginFixture(t, `
wraith.keymap.set("prompt.normal", "<A-x>", function() end, "one")
wraith.keymap.set("prompt.normal", "<A-y>", function() end, "two")
wraith.events.on("probe.let", function() wraith.keymap.release("prompt.normal", "<A-x>") end)
wraith.commands.create("release", function() wraith.events.emit("probe.let", {}) end)`)
	mapped := func(key string) bool { return a.keymaps.Lookup("prompt.normal", []string{key}).Exact }
	if !mapped("alt+x") || !mapped("alt+y") {
		t.Fatal("the mappings are missing")
	}
	runWorkspace(t, a, a.runCommand("release"), func(ctx context.Context, loop func(func() tea.Cmd)) error {
		return settled(ctx, loop, func() bool { return !mapped("alt+x") })
	})
	if !mapped("alt+y") {
		t.Fatal("another mapping went as well")
	}
}
