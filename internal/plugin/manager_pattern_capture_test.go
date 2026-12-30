package plugin

import (
	"strings"
	"testing"
)

// TestManagerPatternCaptureRetainsJSONKindsAcrossRetry decodes a fresh original envelope after a failed consumer
// mutates it.
func TestManagerPatternCaptureRetainsJSONKindsAcrossRetry(t *testing.T) {
	r := openManagerRuntime(t, `local json = wraith.json
local subscribe = wraith.events.on
wraith.events.on = function(event, callback)
	if event ~= "test.pattern" then
		return subscribe(event, callback)
	end
	return subscribe(event, function(ctx)
		ctx.data = json.decode('{"array":[],"object":{},"null":null,"value":"original"}')
		callback(ctx)
	end)
end
local attempts = 0
local coordinator = require("wraith.manager.event_coordinator").new(
	{
		{
			event = "test.pattern",
			patterns = { "*" },
			members = {
				{ name = "first", unconditional = false, pattern_indices = { 1 } },
			},
		},
	},
	{
		states = function()
			return { first = { managed = true, loaded = false } }
		end,
		identity = function()
			return "generation"
		end,
	},
	nil,
	function(envelope, cohort)
		attempts = attempts + 1
		assert(envelope.data.null == json.null)
		assert(json.encode(envelope.data.array) == "[]" and json.encode(envelope.data.object) == "{}")
		assert(envelope.data.value == "original" and cohort[1].name == "first")
		if attempts == 1 then
			envelope.data.value = "changed"
			envelope.data.array[1] = "changed"
			envelope.data.object.changed = true
			cohort[1].name = "changed"
			error("retry capture")
		end
		wraith.notify("preserved")
	end
)
wraith.commands.create("retry", function()
	coordinator.retry()
end)`)
	observed := submitPatternEvent(t, r, new("subject"), nil)
	acceptPatternResult(t, r, observed)
	current := map[string]any{"target": "original", "session": map[string]any{"id": "session"}}
	failed := completePatternEvent(t, r, current)
	if failed.Err == nil || !strings.Contains(failed.Err.Error(), "retry capture") || failed.Manifest != nil || len(failed.Effects) != 0 {
		t.Fatalf("failed consumer escaped rollback: %+v", failed)
	}
	result := drivePatternReceipt(t, r, submitManagerCommand(t, r, "retry", ""), current)
	if result.Err != nil || result.Manifest == nil || len(result.Effects) != 2 || result.Effects[0].Name != "resource.release" || result.Effects[1].Name != "notify" || result.Effects[1].Argument != "preserved" {
		t.Fatalf("retry lost original JSON capture: %+v", result)
	}
	acceptPatternResult(t, r, result)
}

// TestManagerPatternCaptureRequiresBoundedEncoding rejects unsupported hosts before registering any observers.
func TestManagerPatternCaptureRequiresBoundedEncoding(t *testing.T) {
	openManagerRuntime(t, `local coordinator = require("wraith.manager.event_coordinator")
local capability = wraith.capabilities.json_encode_limits
wraith.capabilities.json_encode_limits = false
assert(type(coordinator.new({}, nil, nil, nil).retry) == "function")
local group = {
	event = "test.capability",
	patterns = {},
	members = {
		{ name = "first", unconditional = true, pattern_indices = {} },
	},
}
for _, patterned in ipairs({ false, true }) do
	if patterned then
		group.patterns = { "*" }
		group.members[1].unconditional = false
		group.members[1].pattern_indices = { 1 }
	end
	local ok, failure = pcall(coordinator.new, { group }, {}, nil, function() end)
	assert(not ok and tostring(failure):find("bounded json encoding", 1, true))
	assert(#wraith.events.listeners("test.capability") == 0)
end
wraith.capabilities.json_encode_limits = capability
coordinator.new({ group }, {}, nil, function() end)
assert(#wraith.events.listeners("test.capability") == 1)`)
}
