package plugin

import (
	"slices"
	"testing"
)

// TestManagerGeneratedEventsReplayOnlyNewListeners exercises resolved triggers through accepted activation.
func TestManagerGeneratedEventsReplayOnlyNewListeners(t *testing.T) {
	r := openManagerRuntime(t, managerLocalStore+`local generated, configured = 0, 0
wraith.events.on("test.generated", function(ctx)
	wraith.notify("existing:" .. ctx.data.value)
end)
package.preload.app = function()
	return {
		setup = function()
			configured = configured + 1
			wraith.events.on("test.generated", function(ctx)
				wraith.notify("app:" .. ctx.data.value)
			end)
		end,
	}
end

local manager = require("shroud")
manager.setup({
	{ name = "app", dir = "/tmp/app", main = "app", opts = {}, event = "test.generated" },
	{
		name = "app",
		event = function(spec, inherited)
			generated = generated + 1
			assert(spec.name == "app" and #inherited == 1)
			inherited[#inherited + 1] = "test.generated"
			return false
		end,
	},
})
assert(generated == 1 and configured == 0)
assert(#wraith.events.listeners("test.generated") == 2)
wraith.commands.create("verify", function()
	assert(generated == 1 and configured == 1)
	assert(manager.status().packages[1].loaded)
end)
`)
	for _, value := range []string{"first", "second"} {
		pending, err := r.Submit("", "test.generated", map[string]any{"data": map[string]any{"value": value}}, r.Manifest().Config)
		if err != nil {
			t.Fatal(err)
		}
		notices := driveManagerStartup(t, r, receiveResult(t, pending), "app:"+value)
		if !slices.Equal(notices, []string{"existing:" + value, "app:" + value}) {
			t.Fatalf("generated event duplicated or changed its payload: %v", notices)
		}
	}
	managerCommand(t, r, "verify", "")
}

// TestManagerInvalidGeneratedEventsLeaveNoRuntime prevents invalid recipes from publishing startup work.
func TestManagerInvalidGeneratedEventsLeaveNoRuntime(t *testing.T) {
	openManagerRuntime(t, `local manager = require("shroud")
local generated, initialized = 0, 0
local ok, failure = pcall(manager.setup, {
	{
		name = "invalid",
		url = "https://example.com/invalid.git",
		event = function()
			generated = generated + 1
			return "unknown_native_event"
		end,
		init = function()
			initialized = initialized + 1
		end,
	},
})
assert(not ok and tostring(failure):find("unknown event", 1, true))
assert(tostring(failure):find("package invalid", 1, true))
assert(generated == 1 and initialized == 0)
assert(wraith.plugins.state("wraith.manager.runtime") == nil)
assert(#wraith.events.listeners("ready") == 0)
manager.setup({})
assert(wraith.plugins.state("wraith.manager.runtime") == "loaded")
`)
}
