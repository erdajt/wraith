package plugin

import "testing"

// TestOwnedEventListenersFollowNestedOwnersAndPublication isolates resolver and plugin subscriptions.
func TestOwnedEventListenersFollowNestedOwnersAndPublication(t *testing.T) {
	for _, accepted := range []bool{false, true} {
		t.Run(map[bool]string{false: "rejected", true: "accepted"}[accepted], func(t *testing.T) {
			r := openTestRuntime(t, `assert(wraith.capabilities.owned_event_listeners)
local base = wraith.events.on("test.owned", function() end)
local expected = 2

package.preload.inner = function()
	local id
	return {
		setup = function()
			id = wraith.events.on("test.owned", function() end)
		end,
		inspect = function()
			local own = wraith.events.listeners("test.owned", { owned = true })
			assert(#own == 1 and own[1] == id)
		end,
	}
end

package.preload.probe = function()
	return true
end
package.preload.outer = function()
	local first, second
	local function inspect()
		local own = wraith.events.listeners("test.owned", { owned = true })
		assert(#own == expected and own[#own] == second)
		if expected == 2 then
			assert(own[1] == first)
		end
		own[1] = "changed"
		assert(wraith.events.listeners("test.owned", { owned = true })[1] ~= "changed")
	end
	return {
		setup = function()
			first = wraith.events.on("test.owned", function() end)
			wraith.plugins.load("inner")
			second = wraith.events.on("test.owned", function() end)
			wraith.modules.provider(function(name)
				if name == "probe" then
					inspect()
				end
			end)
		end,
		inspect = function(count)
			expected = count
			inspect()
			wraith.plugins.call("inner", "inspect")
			inspect()
		end,
		remove = function()
			wraith.events.off(first)
			expected = 1
			inspect()
			package.loaded.probe = nil
			assert(require("probe"))
		end,
	}
end
wraith.plugins.load("outer")
assert(#wraith.events.listeners("test.owned") == 4)
assert(#wraith.events.listeners("test.owned", { owned = false }) == 4)
assert(wraith.events.listeners("test.owned", { owned = true })[1] == base)

wraith.commands.create("remove", function()
	wraith.plugins.call("outer", "remove")
end)
wraith.commands.create("inspect", function(ctx)
	wraith.plugins.call("outer", "inspect", ctx.accepted and 1 or 2)
	package.loaded.probe = nil
	local thread = coroutine.create(function()
		assert(require("probe"))
	end)
	local ok, err = coroutine.resume(thread)
	assert(ok, err)
	local own = wraith.events.listeners("test.owned", { owned = true })
	assert(#own == 1 and own[1] == base)
end)
`)
			change := submitManagerCommand(t, r, "remove", "")
			if change.Err != nil || change.Manifest == nil || len(change.Effects) != 0 {
				t.Fatalf("owned listener removal: %+v", change)
			}
			if err := r.Acknowledge(change.Revision, accepted); err != nil {
				t.Fatal(err)
			}

			manifest := r.Manifest()
			pending, err := r.Submit(manifest.Commands[1].Callback, "", map[string]any{"accepted": accepted}, manifest.Config)
			if err != nil {
				t.Fatal(err)
			}
			result := receiveResult(t, pending)
			if result.Err != nil || result.Manifest != nil || len(result.Effects) != 0 {
				t.Fatalf("owned query leaked registrations or ignored publication: %+v", result)
			}
		})
	}
}

// TestOwnedEventListenerOptionsRejectAmbiguousFilters preserves the unfiltered default.
func TestOwnedEventListenerOptionsRejectAmbiguousFilters(t *testing.T) {
	r := openTestRuntime(t, `local id = wraith.events.on("test.owned", function() end)
for _, options in ipairs({ {}, { owned = false }, { owned = true } }) do
	local ids = wraith.events.listeners("test.owned", options)
	assert(#ids == 1 and ids[1] == id)
end
for _, options in ipairs({ true, "owner", { owner = "config" }, { owned = 1 }, { owned = "true" } }) do
	assert(not pcall(wraith.events.listeners, "test.owned", options))
end
assert(wraith.events.listeners("test.owned")[1] == id)
assert(#wraith.events.listeners("test.absent", { owned = true }) == 0)
local captured = wraith.events.listeners
wraith.hooks.add("before_request", function()
	assert(not pcall(captured, "test.owned", { owned = true }))
end)
`)
	_, err := r.Transform(t.Context(), HookRequest{Kind: "before_request", Purpose: "chat", Request: &RequestData{Model: "local"}})
	if err == nil {
		t.Fatal("owned filter bypassed the captured pure hook guard")
	}
}
