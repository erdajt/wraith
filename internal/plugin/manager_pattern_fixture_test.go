package plugin

import (
	"encoding/json"
	"fmt"
	"testing"
)

// openPatternRuntime keeps coordinator lifecycles real while isolating package storage and final dispatch.
func openPatternRuntime(t *testing.T, declarations string, startup bool) *Runtime {
	t.Helper()
	return openManagerRuntime(t, fmt.Sprintf(`local generation = 0
for _, name in ipairs({ "first", "second" }) do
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
local states = { first = { managed = true, loaded = false }, second = { managed = true, loaded = false } }
local loader = {
	identity = function(name)
		if wraith.plugins.state(name) == "loaded" then
			return wraith.plugins.call(name, "identity")
		end
	end,
	states = function()
		return states
	end,
	refresh = function() end,
	initialize_one = function()
		return false
	end,
}
local startup
if %t then
	startup = require("wraith.manager.startup").new(
		{ ordered = { { name = "first" }, { name = "second" } }, start = {} },
		{
			status = function() end,
			inspect = function()
				return {}
			end,
			missing = function()
				return {}
			end,
			cancel = function() end,
		},
		loader,
		function() end,
		function() end
	)
end
local receipts = require("wraith.manager.install_continuations")
local declared = %s
for _, spec in ipairs(declared) do
	spec.event = require("wraith.manager.spec_events").normalize(spec.event, 512)
end
local groups = require("wraith.manager.event_groups").new({ ordered = declared })
local coordinator = require("wraith.manager.event_coordinator").new(groups, loader, startup, function(envelope, cohort)
	local names, identities = {}, {}
	for index, member in ipairs(cohort) do
		names[index], identities[index] = member.name, member.identity
	end
	wraith.notify(
		wraith.json.encode({
			event = envelope.event,
			data = envelope.data,
			match = envelope.match,
			observed = envelope.observed,
			target = envelope.target,
			session = envelope.session,
			patterned = envelope.patterned,
			names = names,
			identities = identities,
		})
	)
end)
wraith.commands.create("retry", function()
	if startup then
		startup.retry()
	else
		coordinator.retry()
	end
end)
wraith.commands.create("finish", function()
	startup.step()
end)
wraith.commands.create("cancel", function()
	if startup then
		startup.cancel()
	else
		receipts.cancel_all()
	end
end)
wraith.commands.create("inspect", function(ctx)
	assert(#receipts.pending() == tonumber(ctx.argument))
end, "inspect", { arguments = true })
wraith.commands.create("eligibility", function(ctx)
	for _, state in pairs(states) do
		state.loaded = ctx.argument == "loaded"
		state.managed = ctx.argument ~= "unmanaged"
	end
end, "eligibility", { arguments = true })
wraith.commands.create("subscriber", function()
	wraith.events.on("test.pattern", function() end)
	wraith.notify(wraith.json.encode(wraith.events.listeners("test.pattern")))
end)
wraith.commands.create("remove", function(ctx)
	wraith.plugins.unload(ctx.argument)
	package.loaded[ctx.argument] = nil
	states[ctx.argument].managed = false
end, "remove", { arguments = true })
wraith.commands.create("load", function(ctx)
	wraith.plugins.load(ctx.argument, {}, { dependency = false })
	states[ctx.argument].managed = true
end, "load", { arguments = true })
wraith.commands.create("replace", function(ctx)
	wraith.plugins.unload(ctx.argument)
	package.loaded[ctx.argument] = nil
	wraith.plugins.load(ctx.argument, {}, { dependency = false })
end, "replace", { arguments = true })`, startup, declarations))
}

// submitPatternEvent captures an occurrence through the bounded host observer callback.
func submitPatternEvent(t *testing.T, r *Runtime, subject *string, data any) Result {
	t.Helper()
	snapshot := map[string]any{"data": data, "target": "original", "session": map[string]any{"id": "session"}}
	if subject != nil {
		snapshot["match"] = *subject
	}
	pending, err := r.Submit("", "test.pattern", snapshot, r.Manifest().Config)
	if err != nil {
		t.Fatal(err)
	}
	return receiveResult(t, pending)
}

// acceptPatternResult applies only the managed lifecycle effects used by the coordinator.
func acceptPatternResult(t *testing.T, r *Runtime, result Result) {
	t.Helper()
	if result.Err != nil {
		t.Fatal(result.Err)
	}
	if result.Manifest != nil {
		if err := r.Acknowledge(result.Revision, true); err != nil {
			t.Fatal(err)
		}
	}
	for _, effect := range result.Effects {
		switch effect.Name {
		case "resource.activate":
			if err := r.Activate([]string{effect.Argument}); err != nil {
				t.Fatal(err)
			}
		case "resource.release":
			r.DiscardResources([]string{effect.Argument})
		}
	}
}

// drivePatternReceipt follows targeted observer and scheduled attempts without accepting final consumption.
func drivePatternReceipt(t *testing.T, r *Runtime, result Result, snapshot map[string]any) Result {
	t.Helper()
	for len(result.Effects) == 1 {
		effect := result.Effects[0]
		if effect.Name != "event.dispatch" && effect.Name != "schedule.callback" {
			break
		}
		acceptPatternResult(t, r, result)
		if effect.Name == "event.dispatch" {
			result = deliverManagerEvent(t, r, effect)
			continue
		}
		pending, err := r.Submit(effect.Argument, "", snapshot, r.Manifest().Config)
		if err != nil {
			t.Fatal(err)
		}
		result = receiveResult(t, pending)
	}
	return result
}

// completePatternEvent delivers one real matcher completion and follows its targeted receipt wake.
func completePatternEvent(t *testing.T, r *Runtime, snapshot map[string]any) Result {
	t.Helper()
	pending, err := r.SubmitResource(receiveResource(t, r), snapshot, r.Manifest().Config)
	if err != nil {
		t.Fatal(err)
	}
	return drivePatternReceipt(t, r, receiveResult(t, pending), snapshot)
}

// patternNotice decodes the dispatch spy without relying on object serialization order.
func patternNotice(t *testing.T, result Result) map[string]any {
	t.Helper()
	if result.Err != nil {
		t.Fatal(result.Err)
	}
	for _, effect := range result.Effects {
		if effect.Name != "notify" {
			continue
		}
		var notice map[string]any
		if err := json.Unmarshal([]byte(effect.Argument), &notice); err != nil {
			t.Fatal(err)
		}
		return notice
	}
	t.Fatalf("missing coordinator dispatch: %+v", result)
	return nil
}
