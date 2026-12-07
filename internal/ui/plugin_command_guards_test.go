package ui

import (
	"strings"
	"testing"
)

// TestTypedCommandReplayKeepsOriginalInput checks saved context against a later callback's current input.
func TestTypedCommandReplayKeepsOriginalInput(t *testing.T) {
	for _, test := range []struct {
		name   string
		change func(*App)
	}{
		{"draft", func(a *App) { a.Prompt.Set("changed") }},
		{"cursor", func(a *App) { a.Prompt.Pos++ }},
		{"mode", func(a *App) { a.Prompt.Mode = "insert" }},
		{"session", func(a *App) { a.Session.ID = "changed-session" }},
		{"focus", func(a *App) { a.focus = "chat" }},
	} {
		t.Run(test.name, func(t *testing.T) {
			a := pluginFixture(t, `
local original
wraith.commands.create("capture", function(ctx)
	if ctx.command.origin == "replay" then
		wraith.prompt.set("unexpected replay")
	else
		original = ctx
	end
end)
wraith.commands.create("replay", function()
	wraith.commands.replay("capture", original)
end)
`)
			a.Prompt.Set("original")
			a.Prompt.Mode, a.Prompt.Pos = "normal", 0
			a.Update(a.runAction("command.capture", "")())
			test.change(a)
			before, cursor := a.Prompt.String(), a.Prompt.Pos
			result := a.runAction("command.replay", "")().(pluginResultMsg)
			result.Explicit = true
			_, next := a.Update(result)
			if next != nil || a.Prompt.String() != before || a.Prompt.Pos != cursor || !strings.Contains(a.notice, "replay input changed") {
				t.Fatalf("stale %s replay changed current input: %q at %d; %s", test.name, a.Prompt.String(), a.Prompt.Pos, a.notice)
			}
			if len(a.inputHistory) != 0 {
				t.Fatal("typed replay fabricated user input history")
			}
		})
	}
}

// TestTypedCommandRejectsRetiredRuntimeAndOwners drops retained effects across lifecycle changes.
func TestTypedCommandRejectsRetiredRuntimeAndOwners(t *testing.T) {
	for _, change := range []string{"owner", "runtime"} {
		t.Run(change, func(t *testing.T) {
			a := pluginFixture(t, `
package.preload.worker = function()
	return {
		setup = function()
			wraith.commands.create("produce", function()
				wraith.commands.run("theme", { argument = "nord" })
			end)
		end,
	}
end
wraith.plugins.load("worker")
wraith.commands.create("unload", function()
	wraith.plugins.unload("worker")
end)
`)
			a.Prompt.Set("original")
			theme := a.Config.Theme
			result := a.runAction("command.produce", "")().(pluginResultMsg)
			result.Explicit = true
			if change == "owner" {
				a.Update(a.runAction("command.unload", "")())
			} else {
				a.plugins = pluginFixture(t, "").plugins
			}
			_, next := a.Update(result)
			if next != nil || a.Config.Theme != theme || a.Prompt.String() != "original" || len(a.inputHistory) != 0 {
				t.Fatalf("retired %s command changed workspace", change)
			}
			if change == "owner" && !strings.Contains(a.notice, "unloaded") {
				t.Fatalf("retired producer lease went unchecked: %s", a.notice)
			}
		})
	}
}

// TestTypedNativeCommandsKeepWorkspaceGuards preserves busy, demo and protected surface restrictions.
func TestTypedNativeCommandsKeepWorkspaceGuards(t *testing.T) {
	for _, test := range []struct {
		name, command, notice string
		change                func(*App)
	}{
		{"busy", "theme", "wait for the current operation", func(a *App) { a.busy = true }},
		{"demo", "clear", "disabled in demo mode", func(a *App) { a.demo = true }},
		{"approval", "theme", "finish or cancel", func(a *App) { a.proposal, a.popup = &proposal{Command: "printf approved"}, &menu{Kind: "approval"} }},
		{"terminal", "theme", "return to the conversation", func(a *App) { a.focus = "terminal0" }},
	} {
		t.Run(test.name, func(t *testing.T) {
			a := pluginFixture(t, `
wraith.commands.create("produce", function(ctx)
	wraith.commands.run(ctx.argument, { argument = "nord" })
end)
`)
			a.Prompt.Set("original")
			theme, session := a.Config.Theme, a.Session.ID
			test.change(a)
			result := a.callPlugin(a.pluginManifest.Commands[0].Callback, "", test.command)()
			_, next := a.Update(result)
			if next != nil || a.Config.Theme != theme || a.Prompt.String() != "original" || a.Session.ID != session || !strings.Contains(a.notice, test.notice) {
				t.Fatalf("typed native command bypassed %s: %s", test.name, a.notice)
			}
			if len(a.inputHistory) != 0 {
				t.Fatal("rejected typed command fabricated user input history")
			}
			if test.name == "approval" && (a.proposal == nil || a.popup == nil || a.popup.Kind != "approval") {
				t.Fatal("typed command dismissed the approval")
			}
		})
	}
}
