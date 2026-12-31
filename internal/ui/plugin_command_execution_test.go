package ui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// TestCommandRunOrdersChildrenBeforeParent keeps typed command effects inside the callback chain.
func TestCommandRunOrdersChildrenBeforeParent(t *testing.T) {
	a := pluginFixture(t, `wraith.commands.create("child", function(ctx)
	assert(ctx.argument == "  raw  ")
	assert(ctx.command.origin == "action" and ctx.command.bang)
	wraith.prompt.set("child")
end, "child", { bang = true })
wraith.commands.create("verify", function(ctx)
	assert(ctx.prompt == "child")
	wraith.notify("complete")
end)
wraith.commands.create("parent", function()
	wraith.commands.run("child", { argument = "  raw  ", bang = true })
	wraith.commands.run("verify")
end)
`)
	runScheduledProgram(t, a, a.runCommand("parent"))
	if a.Prompt.String() != "child" || len(a.inputHistory) != 1 || a.inputHistory[0] != "/parent" {
		t.Fatalf("command ordering or history changed: %q; %v", a.Prompt.String(), a.inputHistory)
	}
}

// TestCommandReplayPublishesReplacement retains original input after a lazy definition loads.
func TestCommandReplayPublishesReplacement(t *testing.T) {
	a := pluginFixture(t, `wraith.commands.create("probe", function(ctx)
	wraith.commands.create("probe", function(current)
		assert(current.command.origin == "replay")
		assert(current.command.source_origin == "slash")
		assert(current.command.typed_name == "probe!" and current.command.bang)
		assert(current.argument == "raw  'unfinished  ")
		wraith.prompt.set("replacement")
	end, "loaded", { replace = true, bang = true })
	wraith.commands.replay("probe", ctx)
	wraith.notify("complete")
end, "placeholder", { bang = true })
`)
	runScheduledProgram(t, a, a.runCommand("/probe! raw  'unfinished  "))
	if a.Prompt.String() != "replacement" || len(a.inputHistory) != 1 {
		t.Fatalf("replay lost input or added history: %q; %v", a.Prompt.String(), a.inputHistory)
	}
}

// TestCommandRunNativeAliasesAvoidOverrides keeps native aliases bound to native handlers.
func TestCommandRunNativeAliasesAvoidOverrides(t *testing.T) {
	for _, name := range []string{"h", "q!", "qa!"} {
		t.Run(name, func(t *testing.T) {
			a := pluginFixture(t, `wraith.commands.create("help", function()
	error("native h resolved overridden help")
end, "override", { replace = true })
wraith.commands.create("q", function()
	error("native force quit resolved overridden q")
end, "override", { replace = true })
wraith.commands.create("parent", function(ctx)
	wraith.commands.run(ctx.argument)
end)
`)
			_, cmd := a.Update(a.runCommand("parent " + name)())
			if name == "h" {
				if cmd != nil || a.popup == nil || a.popup.Kind != "help" {
					t.Fatalf("native help did not open: %s", a.notice)
				}
			} else if cmd == nil {
				t.Fatalf("native quit did not run: %s", a.notice)
			} else if _, ok := cmd().(tea.QuitMsg); !ok {
				t.Fatal("native quit dispatched another handler")
			}
			if len(a.inputHistory) != 1 {
				t.Fatalf("typed execution fabricated history: %v", a.inputHistory)
			}
		})
	}
}

// TestCommandRunNativeTrimsAtDispatch preserves native parsing without applying plugin limits.
func TestCommandRunNativeTrimsAtDispatch(t *testing.T) {
	a := pluginFixture(t, `wraith.commands.create("parent", function()
	wraith.commands.run("set", { argument = string.rep(" ", 9000) .. "theme nord  " })
	wraith.notify("complete")
end)
`)
	runScheduledProgram(t, a, a.runCommand("parent"))
	if a.Config.Theme != "nord" || len(a.inputHistory) != 1 {
		t.Fatalf("native argument handling changed: %s; %v", a.Config.Theme, a.inputHistory)
	}
}

// TestCommandRunRejectsChangedAcceptedDefinition prevents late overrides from stealing queued work.
func TestCommandRunRejectsChangedAcceptedDefinition(t *testing.T) {
	for _, name := range []string{"help", "child"} {
		t.Run(name, func(t *testing.T) {
			a := pluginFixture(t, `wraith.commands.create("child", function()
	wraith.prompt.set("must not run")
end)
wraith.commands.create("parent", function(ctx)
	wraith.commands.run(ctx.argument)
	wraith.prompt.set("parent tail must not run")
end)
wraith.commands.create("replace", function(ctx)
	wraith.commands.create(ctx.argument, function()
		wraith.prompt.set("replacement must not run")
	end, "replacement", { replace = true })
end)
`)
			result := a.runCommand("parent " + name)().(pluginResultMsg)
			a.Update(a.runCommand("replace " + name)())
			_, next := a.Update(result)
			if next != nil || a.Prompt.String() != "" || a.popup != nil || !strings.Contains(a.notice, "destination changed") {
				t.Fatalf("changed destination was dispatched: %s", a.notice)
			}
		})
	}
}

// TestCommandRunNativeWriteForceSendsDraft keeps the literal write alias independent of overrides.
func TestCommandRunNativeWriteForceSendsDraft(t *testing.T) {
	a := pluginFixture(t, `wraith.commands.create("w", function()
	error("native w! resolved overridden w")
end, "override", { replace = true })
wraith.commands.create("send", function()
	wraith.commands.run("w!")
end)
`)
	a.Prompt.Set("/set theme nord")
	a.Update(a.runAction("command.send", "")())
	if a.Config.Theme != "nord" || a.Prompt.String() != "" {
		t.Fatalf("native write did not submit the draft: %q; %s", a.Prompt.String(), a.notice)
	}
	if len(a.inputHistory) != 1 || a.inputHistory[0] != "/set theme nord" {
		t.Fatalf("write command added synthetic history: %v", a.inputHistory)
	}
}

// TestCommandRunRejectsProducerRetiredByPublication checks leases after a callback publishes unloads.
func TestCommandRunRejectsProducerRetiredByPublication(t *testing.T) {
	a := pluginFixture(t, `package.preload.sender = function()
	return {
		setup = function() end,
		queue = function()
			wraith.commands.run("set", { argument = "theme nord" })
		end,
	}
end
wraith.plugins.load("sender")
wraith.commands.create("retire", function()
	wraith.plugins.call("sender", "queue")
	wraith.plugins.unload("sender")
	wraith.prompt.set("must not run")
end)
`)
	theme := a.Config.Theme
	result := a.runAction("command.retire", "")().(pluginResultMsg)
	if result.Result.Manifest == nil || len(result.Result.Effects) == 0 {
		t.Fatal("test did not stage a command with an unload publication")
	}
	_, cmd := a.Update(result)
	if cmd != nil || a.Config.Theme != theme || a.Prompt.String() != "" || !strings.Contains(a.notice, "plugin unloaded") {
		t.Fatalf("retired producer executed after publication: %s", a.notice)
	}
}
