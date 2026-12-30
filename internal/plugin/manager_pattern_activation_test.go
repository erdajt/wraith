package plugin

import (
	"fmt"
	"strings"
	"testing"
)

// openPatternActivationRuntime uses real package transitions while exposing only user-facing manager controls.
func openPatternActivationRuntime(t *testing.T, fault string) *Runtime {
	t.Helper()
	return openManagerRuntime(t, managerLocalStore+fmt.Sprintf(`local manager = require("shroud")
local fault, setups, refresh = %q, {}, false
local store = require("wraith.manager.store")
local new = store.new
store.new = function(...)
	local instance = new(...)
	local inspect = instance.inspect
	instance.inspect = function()
		if refresh then
			refresh = false
			manager.unload("second")
		end
		return inspect()
	end
	return instance
end
for _, name in ipairs({ "first", "second" }) do
	package.preload[name] = function()
		return {
			setup = function()
				setups[#setups + 1] = name
				if fault == "between" and name == "first" then
					manager.unload("second")
				end
				if fault == "after" and name == "second" then
					manager.unload("first")
				end
				wraith.events.on("test.pattern", function()
					wraith.notify("replayed:" .. name)
				end)
			end,
		}
	end
end
manager.setup({
	{ name = "first", main = "first", dir = "/tmp/first", opts = {}, event = "test.pattern *" },
	{ name = "second", main = "second", dir = "/tmp/second", opts = {}, event = "test.pattern *" },
})
wraith.commands.create("intervene", function()
	if fault == "refresh" then
		refresh = true
	else
		manager.unload("first")
		manager.load("first")
	end
	setups = {}
end)
wraith.commands.create("disarm", function()
	fault = "none"
end)
wraith.commands.create("verify", function(ctx)
	assert(table.concat(setups, ",") == ctx.argument)
	assert(manager.status().pending_actions == 1)
end, "verify", { arguments = true })
wraith.commands.create("pending", function(ctx)
	assert(manager.status().pending_actions == tonumber(ctx.argument))
end, "pending", { arguments = true })
wraith.commands.create("unload", function()
	manager.unload_all()
end)
wraith.commands.create("invalid-cancel", function()
	assert(not pcall(manager.cancel, "missing-operation"))
	assert(manager.status().pending_actions == 1)
end)`, fault))
}

// TestManagerPatternActivationRejectsRetiredGenerations validates the cohort before, between and after real setup
// callbacks.
func TestManagerPatternActivationRejectsRetiredGenerations(t *testing.T) {
	for _, stage := range []string{"before", "refresh", "between", "after"} {
		t.Run(stage, func(t *testing.T) {
			r := openPatternActivationRuntime(t, stage)
			observed := submitPatternEvent(t, r, new("subject"), nil)
			acceptPatternResult(t, r, observed)
			if stage == "before" || stage == "refresh" {
				managerCommand(t, r, "intervene", "")
			}
			current := map[string]any{"target": "original", "session": map[string]any{"id": "session"}}
			failed := completePatternEvent(t, r, current)
			if failed.Err == nil || !strings.Contains(failed.Err.Error(), "lifecycle changed") || failed.Manifest != nil || len(failed.Effects) != 0 {
				t.Fatalf("retired generation escaped activation rollback: %+v", failed)
			}
			want := map[string]string{"before": "", "refresh": "", "between": "first", "after": "first,second"}[stage]
			managerCommand(t, r, "verify", want)
			managerCommand(t, r, "invalid-cancel", "")
			if stage == "before" {
				cancelled := submitManagerCommand(t, r, "shroud", "cancel")
				acceptPatternResult(t, r, cancelled)
				managerCommand(t, r, "pending", "0")
				return
			}
			managerCommand(t, r, "disarm", "")
			retried := drivePatternReceipt(t, r, submitManagerCommand(t, r, "shroud", "retry"), current)
			if retried.Err != nil || retried.Manifest == nil || len(retried.Effects) != 2 || retried.Effects[0].Name != "resource.release" || retried.Effects[1].Name != "event.dispatch" {
				t.Fatalf("explicit retry did not restore activation: %+v", retried)
			}
			acceptPatternResult(t, r, retried)
			managerCommand(t, r, "pending", "0")
		})
	}
}

// TestManagerPatternControlsPreservePublicationAuthority keeps rejected activations retryable and cancellation final.
func TestManagerPatternControlsPreservePublicationAuthority(t *testing.T) {
	for _, control := range []string{"retry", "cancel", "unload"} {
		t.Run(control, func(t *testing.T) {
			r := openPatternActivationRuntime(t, "none")
			observed := submitPatternEvent(t, r, new("subject"), nil)
			acceptPatternResult(t, r, observed)
			managerCommand(t, r, "pending", "1")
			current := map[string]any{"target": "original", "session": map[string]any{"id": "session"}}
			if control == "retry" {
				activation := completePatternEvent(t, r, current)
				if activation.Err != nil || activation.Manifest == nil {
					t.Fatalf("activation failed: %+v", activation)
				}
				if err := r.Acknowledge(activation.Revision, false); err != nil {
					t.Fatal(err)
				}
				managerCommand(t, r, "pending", "1")
				activation = drivePatternReceipt(t, r, submitManagerCommand(t, r, "shroud", "retry"), current)
				if activation.Err != nil || activation.Manifest == nil || len(activation.Effects) != 2 || activation.Effects[1].Name != "event.dispatch" {
					t.Fatalf("rejected publication was not retryable: %+v", activation)
				}
				acceptPatternResult(t, r, activation)
			} else {
				completion := receiveResource(t, r)
				name, argument := control, ""
				if control == "cancel" {
					name, argument = "shroud", control
				}
				cancelled := submitManagerCommand(t, r, name, argument)
				acceptPatternResult(t, r, cancelled)
				if r.ResourceValid(completion) {
					t.Fatal("cancelled completion retained authority")
				}
			}
			managerCommand(t, r, "pending", "0")
			empty := submitManagerCommand(t, r, "shroud", "retry")
			if empty.Err == nil || !strings.Contains(empty.Err.Error(), "no pending package startup or actions") {
				t.Fatalf("empty retry unexpectedly succeeded: %+v", empty)
			}
		})
	}
}
