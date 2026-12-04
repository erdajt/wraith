package ui

import (
	"context"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/plugin"
)

// TestPublicAliasChildrenFinishBeforeParent orders both command effect formats through visible aliases.
func TestPublicAliasChildrenFinishBeforeParent(t *testing.T) {
	for _, dispatch := range []string{`wraith.action("command.Child")`, `wraith.commands.run("Child")`} {
		t.Run(dispatch, func(t *testing.T) {
			a := pluginFixture(t, `
wraith.commands.create("child", function(ctx)
	assert(ctx.command.name == "child" and ctx.command.typed_name == "Child")
	wraith.prompt.set("child")
end, "child", { aliases = { "Child" } })
wraith.commands.create("verify", function(ctx)
	assert(ctx.prompt == "child")
	wraith.prompt.set("parent after child")
	wraith.notify("complete")
end, "verify", { aliases = { "Verify" } })
wraith.commands.create("parent", function()
	`+dispatch+`
	wraith.commands.run("Verify")
end)
`)
			runScheduledProgram(t, a, a.runAction("command.parent", ""))
			if a.notice != "complete" || a.Prompt.String() != "parent after child" || len(a.inputHistory) != 0 {
				t.Fatalf("alias child escaped its parent chain: %s; %q; %v", a.notice, a.Prompt.String(), a.inputHistory)
			}
		})
	}
}

// TestPublicAliasReplayPublishesReplacement retains original alias input across lazy replacement.
func TestPublicAliasReplayPublishesReplacement(t *testing.T) {
	a := pluginFixture(t, `
wraith.commands.create("probe", function(ctx)
	wraith.commands.create("probe", function(current)
		assert(current.command.name == "probe" and current.command.typed_name == "Probe!")
		assert(current.command.origin == "replay" and current.command.source_origin == "slash")
		assert(current.command.bang and current.argument == "raw  'unfinished  ")
		wraith.prompt.set("replacement")
	end, "loaded", { aliases = { "Probe" }, replace = true, bang = true })
	wraith.commands.replay("probe", ctx)
	wraith.notify("complete")
end, "placeholder", { aliases = { "Probe" }, bang = true })
`)
	admissionInput(a, "submit", "Probe! raw  'unfinished  ")
	_, cmd := a.Update(tea.KeyMsg{Type: tea.KeyCtrlS})
	if cmd == nil {
		t.Fatalf("placeholder was not admitted: %s", a.notice)
	}
	runScheduledProgram(t, a, cmd)
	if a.Prompt.String() != "replacement" || len(a.inputHistory) != 1 || a.inputHistory[0] != "/Probe! raw  'unfinished" {
		t.Fatalf("alias replay changed input or history: %q; %v", a.Prompt.String(), a.inputHistory)
	}
	entry, ok := a.pluginManifest.LookupCommand("Probe")
	if !ok || entry.Description != "loaded" {
		t.Fatal("alias replay did not publish replacement metadata")
	}
}

// TestPublicAliasChildKeepsManagedInvocation completes a provider through its scheduled alias child.
func TestPublicAliasChildKeepsManagedInvocation(t *testing.T) {
	for _, dispatch := range []string{`wraith.action("command.Child")`, `wraith.commands.run("Child")`} {
		t.Run(dispatch, func(t *testing.T) {
			a := pluginFixture(t, `
wraith.commands.create("child", function(ctx)
	assert(ctx.invocation ~= nil)
	assert(ctx.command.name == "child" and ctx.command.typed_name == "Child")
	wraith.schedule(function(next)
		assert(next.invocation.id == ctx.invocation.id)
		wraith.invocation.finish(ctx.invocation.id, { content = "alias child" })
	end)
end, "child", { aliases = { "Child" } })
wraith.providers.register("custom", {
	models = function() end,
	show = function() end,
	chat = function()
		`+dispatch+`
	end,
})
`)
			call, start := uiInvocation(t, a)
			result := a.callPluginInvocation(start)().(pluginInvocationResultMsg).Result
			complete := func() tea.Msg {
				event, err := call.Next(t.Context())
				if err != nil || !event.Final || event.Error != "" || string(event.Data) != `{"content":"alias child"}` {
					return pluginResultMsg{Runtime: a.plugins, Result: plugin.Result{Err: context.Canceled}}
				}
				return pluginResultMsg{Runtime: a.plugins, Explicit: true, Result: plugin.Result{Effects: []plugin.Effect{{Name: "notify", Argument: "complete"}}}}
			}
			runScheduledProgram(t, a, tea.Batch(a.applyPluginResult(result), complete))
			if len(a.inputHistory) != 0 {
				t.Fatal("managed alias child fabricated input history")
			}
		})
	}
}
