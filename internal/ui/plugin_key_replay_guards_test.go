package ui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// TestMappedReplayRejectsChangedInput checks original receipts even for background callbacks.
func TestMappedReplayRejectsChangedInput(t *testing.T) {
	for _, test := range []struct {
		name   string
		change func(*App)
	}{
		{"draft", func(a *App) { a.Prompt.Set("changed") }},
		{"cursor", func(a *App) { a.Prompt.Pos++ }},
		{"mode", func(a *App) { a.Prompt.Mode = "insert" }},
		{"count", func(a *App) { a.Prompt.Count = "7" }},
		{"operator", func(a *App) { a.Prompt.Pending = "d" }},
		{"focus", func(a *App) { a.focus = "chat" }},
		{"session", func(a *App) { a.Session.ID = "different" }},
		{"prefix", func(a *App) {
			a.keyPending, a.keyPendingScope = []tea.KeyMsg{key("g")}, a.keyScope()
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			a := pluginFixture(t, `wraith.commands.create("replay", function(ctx)
	wraith.keymap.replay("x", ctx)
end)`)
			a.Prompt.Set("original")
			a.Prompt.Mode, a.Prompt.Pos = "normal", 0
			result := a.runCommand("replay")().(pluginResultMsg)
			result.Explicit = true
			test.change(a)
			before, cursor := a.Prompt.String(), a.Prompt.Pos

			_, next := a.Update(result)
			if next != nil || a.Prompt.String() != before || a.Prompt.Pos != cursor || !strings.Contains(a.notice, "discarded") {
				t.Fatalf("stale replay changed input: %q at %d; %s", a.Prompt.String(), a.Prompt.Pos, a.notice)
			}
		})
	}
}

// TestMappedReplayDoesNotWriteRawInput keeps unmatched chords out of command and shell input.
func TestMappedReplayDoesNotWriteRawInput(t *testing.T) {
	for _, surface := range []string{"terminal", "command", "approval"} {
		t.Run(surface, func(t *testing.T) {
			a := pluginFixture(t, `wraith.commands.create("replay", function(ctx)
	wraith.keymap.replay("x", ctx)
end)`)
			a.Prompt.Set("draft")
			switch surface {
			case "terminal":
				storeShell(t, a, "scratch")
			case "command":
				a.commandMode, a.command = true, "saved"
			case "approval":
				a.proposal, a.popup = &proposal{Command: "printf approved"}, &menu{Kind: "approval"}
			}
			result := a.callPlugin(a.pluginManifest.Commands[0].Callback, "", "")().(pluginResultMsg)
			_, next := a.Update(result)
			if next != nil || a.Prompt.String() != "draft" || !strings.Contains(a.notice, "native input is unavailable") {
				t.Fatalf("unmatched chord escaped %s: %s", surface, a.notice)
			}
			if surface == "command" && a.command != "saved" || surface == "approval" && a.proposal == nil {
				t.Fatal("replay changed a protected input surface")
			}
		})
	}
}

// TestMappedReplayRetainsActionGuards prevents a mapped action from bypassing an approval.
func TestMappedReplayRetainsActionGuards(t *testing.T) {
	a := pluginFixture(t, `wraith.keymap.set("picker", "x", "prompt.send")
wraith.commands.create("replay", function(ctx)
	wraith.keymap.replay("x", ctx)
end)`)
	a.Prompt.Set("unsent")
	a.proposal, a.popup = &proposal{Command: "printf approved"}, &menu{Kind: "approval"}
	result := a.callPlugin(a.pluginManifest.Commands[0].Callback, "", "")().(pluginResultMsg)
	_, next := a.Update(result)
	if next != nil || a.busy || a.Prompt.String() != "unsent" || a.proposal == nil || !strings.Contains(a.notice, "finish or cancel") {
		t.Fatalf("mapped action bypassed approval: %s", a.notice)
	}
}

// TestMappedReplayRetainsEmergencyKeys keeps quit and cancel ahead of plugin overrides.
func TestMappedReplayRetainsEmergencyKeys(t *testing.T) {
	for _, chord := range []string{"<C-q>", "<C-c>"} {
		t.Run(chord, func(t *testing.T) {
			a := pluginFixture(t, `local function blocked()
	error("emergency mapping must not run")
end
wraith.keymap.set("*", "<C-q>", blocked)
wraith.keymap.set("*", "<C-c>", blocked)
wraith.commands.create("replay", function(ctx)
	wraith.keymap.replay(ctx.argument, ctx)
end, "replay", { arguments = true })`)
			a.Prompt.Set("unsent")
			_, next := a.Update(a.runCommand("replay " + chord)())
			if next != nil || a.Prompt.String() != "unsent" {
				t.Fatal("emergency replay dispatched an override or lost the draft")
			}
			if chord == "<C-q>" && !strings.Contains(a.notice, "unsent draft") {
				t.Fatalf("quit skipped draft guard: %s", a.notice)
			}
			if chord == "<C-c>" && a.Prompt.Mode != "normal" {
				t.Fatal("cancel did not leave insert mode")
			}
		})
	}
}

// TestMappedReplayRejectsRetiredOwners drops effects retained across unload or runtime replacement.
func TestMappedReplayRejectsRetiredOwners(t *testing.T) {
	for _, change := range []string{"owner", "runtime"} {
		t.Run(change, func(t *testing.T) {
			a := pluginFixture(t, `package.preload.worker = function()
	return {
		setup = function()
			wraith.commands.create("replay", function(ctx)
				wraith.keymap.replay("x", ctx)
			end)
		end,
	}
end
wraith.plugins.load("worker")
wraith.commands.create("unload", function()
	wraith.plugins.unload("worker")
end)`)
			a.Prompt.Set("original")
			a.Prompt.Mode, a.Prompt.Pos = "normal", 0
			result := a.runCommand("replay")().(pluginResultMsg)
			result.Explicit = true
			if change == "owner" {
				a.Update(a.runCommand("unload")())
			} else {
				a.plugins = pluginFixture(t, "").plugins
			}

			_, next := a.Update(result)
			if next != nil || a.Prompt.String() != "original" || a.Prompt.Pos != 0 {
				t.Fatalf("retired %s replay edited the draft: %q", change, a.Prompt.String())
			}
			if change == "owner" && !strings.Contains(a.notice, "unloaded") {
				t.Fatalf("owner lease was not checked: %s", a.notice)
			}
		})
	}
}
