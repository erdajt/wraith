package plugin

import (
	"strings"
	"testing"
)

const startupCheckpointFixture = `local receipts = require("wraith.manager.install_continuations")
local generation = 0
for _, name in ipairs({ "matched", "sibling" }) do
	package.preload[name] = function()
		generation = generation + 1
		local identity = generation
		return {
			setup = function() end,
			identity = function()
				return identity
			end,
		}
	end
	wraith.plugins.load(name, {}, { dependency = false })
end
local loader = {
	refresh = function() end,
	initialize_one = function()
		return false
	end,
	identity = function(name)
		if wraith.plugins.state(name) == "loaded" then
			return wraith.plugins.call(name, "identity")
		end
	end,
}
local store = {
	status = function() end,
	inspect = function()
		return {}
	end,
	missing = function()
		return {}
	end,
	cancel = function() end,
}
local startup = require("wraith.manager.startup").new(
	{ ordered = { { name = "matched" }, { name = "sibling" } }, start = {} },
	store,
	loader,
	function() end,
	function() end
)
local check, operation
wraith.commands.create("capture", function()
	local names = { "matched", "sibling" }
	local context = { target = "original", session = { id = "session" } }
	check, operation = startup.checkpoint(names, context)
	assert(type(operation) == "string")
	names[1], context.target, context.session.id = "changed", "changed", "changed"
	receipts.add(operation, function(ctx)
		local cohort = check({ "matched" }, ctx)
		wraith.notify(cohort[1].name)
	end)
end)
wraith.commands.create("check", function(ctx)
	local selected = { ctx.argument }
	local context = { target = "original", session = { id = "session" } }
	local cohort = check(selected, context)
	assert(#cohort == 1 and cohort[1].name == ctx.argument)
	assert(cohort[1].identity == loader.identity(ctx.argument))
	cohort[1].name, cohort[1].identity = "changed", -1
	selected[1], context.target, context.session.id = "changed", "changed", "changed"
	cohort = check({ ctx.argument }, { target = "original", session = { id = "session" } })
	assert(cohort[1].name == ctx.argument and cohort[1].identity == loader.identity(ctx.argument))
	wraith.notify("valid")
end, "check", { arguments = true })
wraith.commands.create("replace", function(ctx)
	wraith.plugins.unload(ctx.argument)
	package.loaded[ctx.argument] = nil
	wraith.plugins.load(ctx.argument, {}, { dependency = false })
end, "replace", { arguments = true })
wraith.commands.create("remove", function()
	wraith.plugins.unload("matched")
	package.loaded.matched = nil
end)
wraith.commands.create("load", function()
	wraith.plugins.load("matched", {}, { dependency = false })
end)
wraith.commands.create("finish", function()
	startup.step()
end)
wraith.commands.create("cancel", function()
	startup.cancel()
end)
wraith.commands.create("wake", function()
	receipts.wake(operation)
end)
wraith.commands.create("inspect", function(ctx)
	assert(#receipts.pending() == tonumber(ctx.argument))
end, "inspect", { arguments = true })`

// TestManagerStartupCheckpointChecksSelectedLifecycles detaches capture state while ignoring unmatched generations.
func TestManagerStartupCheckpointChecksSelectedLifecycles(t *testing.T) {
	for _, mode := range []string{"accepted", "original missing", "unselected replaced", "selected replaced before", "selected replaced after", "unknown selected", "rejected completion"} {
		t.Run(mode, func(t *testing.T) {
			r := openManagerRuntime(t, startupCheckpointFixture)
			if mode == "original missing" {
				managerCommand(t, r, "remove", "")
			}
			managerCommand(t, r, "capture", "")
			if mode == "original missing" {
				managerCommand(t, r, "load", "")
			}
			if mode == "selected replaced before" {
				managerCommand(t, r, "replace", "matched")
			}
			finished := submitManagerCommand(t, r, "finish", "")
			if finished.Err != nil || finished.Manifest == nil || len(finished.Effects) != 1 {
				t.Fatalf("startup completion: %+v", finished)
			}
			if err := r.Acknowledge(finished.Revision, mode != "rejected completion"); err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "unselected replaced":
				managerCommand(t, r, "replace", "sibling")
			case "selected replaced after":
				managerCommand(t, r, "replace", "matched")
			}
			selected := "matched"
			if mode == "unknown selected" {
				selected = "unknown"
			}
			result := submitManagerCommand(t, r, "check", selected)
			problem := ""
			switch mode {
			case "selected replaced before", "selected replaced after":
				problem = "lifecycle changed"
			case "unknown selected":
				problem = "captured"
			case "rejected completion":
				problem = "has not completed"
			}
			if problem != "" {
				if result.Err == nil || !strings.Contains(result.Err.Error(), problem) || result.Manifest != nil || len(result.Effects) != 0 {
					t.Fatalf("invalid checkpoint accepted: %+v, want %s", result, problem)
				}
			} else if result.Err != nil || len(result.Effects) != 1 || result.Effects[0].Argument != "valid" {
				t.Fatalf("valid selected checkpoint rejected: %+v", result)
			}
		})
	}
}

// TestManagerStartupCheckpointCannotReviveCancelledReceipt leaves continuation authority in live subscriptions.
func TestManagerStartupCheckpointCannotReviveCancelledReceipt(t *testing.T) {
	r := openManagerRuntime(t, startupCheckpointFixture)
	managerCommand(t, r, "remove", "")
	managerCommand(t, r, "capture", "")
	managerCommand(t, r, "load", "")
	wake := submitManagerCommand(t, r, "wake", "")
	if wake.Err != nil || len(wake.Effects) != 1 {
		t.Fatalf("receipt wake: %+v", wake)
	}
	scheduled := deliverManagerEvent(t, r, wake.Effects[0])
	if scheduled.Err != nil || len(scheduled.Effects) != 1 || scheduled.Effects[0].Name != "schedule.callback" {
		t.Fatalf("scheduled receipt: %+v", scheduled)
	}
	finished := submitManagerCommand(t, r, "finish", "")
	if finished.Err != nil || finished.Manifest == nil {
		t.Fatalf("startup completion: %+v", finished)
	}
	if err := r.Acknowledge(finished.Revision, false); err != nil {
		t.Fatal(err)
	}
	managerCommand(t, r, "cancel", "")
	managerCommand(t, r, "inspect", "0")
	pending, err := r.Submit(scheduled.Effects[0].Argument, "", map[string]any{"target": "original", "session": map[string]any{"id": "session"}}, r.Manifest().Config)
	if err != nil {
		t.Fatal(err)
	}
	result := receiveResult(t, pending)
	if result.Err != nil || result.Manifest != nil || len(result.Effects) != 0 {
		t.Fatalf("cancelled receipt used stale completion state: %+v", result)
	}
}

// TestManagerStartupCheckpointRequiresCompletedIdentity rejects an unavailable candidate after startup cancellation.
func TestManagerStartupCheckpointRequiresCompletedIdentity(t *testing.T) {
	r := openManagerRuntime(t, startupCheckpointFixture)
	managerCommand(t, r, "remove", "")
	managerCommand(t, r, "capture", "")
	managerCommand(t, r, "cancel", "")
	result := submitManagerCommand(t, r, "check", "matched")
	if result.Err == nil || !strings.Contains(result.Err.Error(), "lifecycle changed") || result.Manifest != nil || len(result.Effects) != 0 {
		t.Fatalf("uncaptured completion accepted nil identity: %+v", result)
	}
}

// TestManagerStartupCheckpointRejectsInvalidMembership validates captured and selected names before lifecycle checks.
func TestManagerStartupCheckpointRejectsInvalidMembership(t *testing.T) {
	r := openManagerRuntime(t, startupCheckpointFixture+`wraith.commands.create("validate", function(ctx)
	local oversized = {}
	for index = 1, 64 do
		oversized[index] = "matched"
	end
	for _, names in ipairs({
		false,
		"matched",
		{ 1 },
		{ "unknown" },
		{ "matched", "matched" },
		{ [2] = "matched" },
		{ name = "matched" },
		oversized,
	}) do
		local ok
		if ctx.argument == "capture" then
			ok = pcall(startup.checkpoint, names)
		else
			ok = pcall(check, names, { target = "original", session = { id = "session" } })
		end
		assert(not ok, "accepted invalid membership")
	end
	if ctx.argument == "capture" then
		assert(type(startup.checkpoint(nil)) == "function")
	else
		assert(#check({}, { target = "original", session = { id = "session" } }) == 0)
		local cohort = check({ "sibling", "matched" }, { target = "original", session = { id = "session" } })
		assert(cohort[1].name == "sibling" and cohort[2].name == "matched")
	end
end, "validate", { arguments = true })`)
	managerCommand(t, r, "validate", "capture")
	managerCommand(t, r, "capture", "")
	finished := submitManagerCommand(t, r, "finish", "")
	if finished.Err != nil || finished.Manifest == nil {
		t.Fatalf("startup completion: %+v", finished)
	}
	if err := r.Acknowledge(finished.Revision, true); err != nil {
		t.Fatal(err)
	}
	managerCommand(t, r, "validate", "selected")
}
