package plugin

import (
	"fmt"
	"testing"
)

// fallback lifecycles consume one reserved slot only when an explicit rhs needs them.
// the lazy packages never load and share the shortest directory: the manager reads every letter of it many times.
func TestManagerKeysReserveExactLifecycleCapacity(t *testing.T) {
	for _, test := range []struct {
		name, action string
		foreign      bool
		accept       bool
		fallback     bool
	}{
		{name: "explicit rhs at capacity", action: "function() end", accept: true, fallback: true},
		{name: "explicit rhs exceeds capacity", action: "function() end", foreign: true, fallback: true},
		{name: "nil rhs with foreign owner", action: "nil", foreign: true, accept: true},
		{name: "noop rhs with foreign owner", action: `"<nop>"`, foreign: true, accept: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			r := openManagerRuntime(t, fmt.Sprintf(`local manager = require("shroud")
local initialized = 0
local foreign, accepted, fallback = %t, %t, %t
local directory = %q
if foreign then
	package.preload.foreign = function()
		return {
			setup = function()
				wraith.commands.create("foreign-preserved", function()
					wraith.notify("foreign")
				end)
			end,
		}
	end
	wraith.plugins.load("foreign")
end

local specs = {}
for index = 1, 63 do
	specs[index] = {
		name = "capacity-" .. index,
		dir = directory,
		lazy = true,
		init = function()
			initialized = initialized + 1
		end,
	}
end
specs[1].keys = { { "z", %s, mode = "chat.normal" } }
local ok, err = pcall(manager.setup, specs)
if accepted then
	assert(ok, tostring(err))
else
	assert(
		not ok and tostring(err):find("managed packages exceed available lifecycle capacity", 1, true),
		tostring(err)
	)
end

wraith.commands.create("check", function()
	assert(initialized == (accepted and 63 or 0), tostring(initialized))
	assert((wraith.plugins.state("wraith.manager.runtime") == "loaded") == accepted)
	assert((wraith.plugins.state("wraith.manager.keys.fallback") == "loaded") == fallback)
	assert((wraith.plugins.state("foreign") == "loaded") == foreign)
	if accepted then
		for _, row in ipairs(manager.status().packages) do
			assert(row.managed and not row.loaded)
		end
	end
end)`, test.foreign, test.accept, test.accept && test.fallback, "/", test.action))
			managerCommand(t, r, "check", "")
			if test.foreign {
				result := managerCommand(t, r, "foreign-preserved", "")
				if len(result.Effects) != 1 || result.Effects[0].Argument != "foreign" {
					t.Fatalf("capacity validation changed the foreign owner: %+v", result)
				}
			}
		})
	}
}
