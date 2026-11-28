package plugin

import (
	"fmt"
	"strings"
	"testing"
)

// reserved wrapper collisions leave the unrelated owner and its registrations intact.
func TestManagerKeysPreserveForeignFallbackCollision(t *testing.T) {
	r := openManagerRuntime(t, fmt.Sprintf(`local name = "wraith.manager.keys.fallback"
local foreign = function()
	return {
		setup = function()
			wraith.keymap.set("chat.normal", "z", function()
				wraith.notify("foreign")
			end)
		end,
	}
end
package.preload[name] = foreign
wraith.plugins.load(name)
local loaded = package.loaded[name]

wraith.commands.create("attempt", function()
	require("shroud").setup({
		{
			name = "app",
			dir = %q,
			keys = { { "z", function() end, mode = "chat.normal" } },
		},
	})
end)
wraith.commands.create("check", function()
	assert(wraith.plugins.state(name) == "loaded")
	assert(package.preload[name] == foreign and package.loaded[name] == loaded)
	assert(wraith.plugins.state("wraith.manager.runtime") == nil)
end)`, t.TempDir()))
	before := managerKeyAction(t, r)
	result := submitManagerCommand(t, r, "attempt", "")
	if result.Err == nil || !strings.Contains(result.Err.Error(), "reserved package wrapper already exists") || result.Manifest != nil || len(result.Effects) != 0 {
		t.Fatalf("reserved foreign wrapper was accepted: %+v", result)
	}
	managerCommand(t, r, "check", "")
	if managerKeyAction(t, r) != before {
		t.Fatal("failed manager setup replaced an unrelated key")
	}
	result = submitManagerKey(t, r)
	if result.Err != nil || len(result.Effects) != 1 || result.Effects[0].Argument != "foreign" {
		t.Fatalf("foreign mapping stopped working: %+v", result)
	}
}

// placeholders and fallback callbacks share the host budget without leaking partial registrations.
func TestManagerKeysRejectCallbackOverflowAtomically(t *testing.T) {
	r := openManagerRuntime(t, fmt.Sprintf(`for index = 1, 504 do
	wraith.keymap.set("chat.normal", "x" .. index, function()
		wraith.notify("foreign:" .. index)
	end)
end

wraith.commands.create("check", function()
	assert(wraith.plugins.state("wraith.manager.runtime") == nil)
	assert(wraith.plugins.state("wraith.manager.keys.fallback") == nil)
end)
local keys = {}
for index = 1, 4 do
	keys[index] = { "z" .. index, function() end, mode = "chat.normal" }
end
local ok, err = pcall(require("shroud").setup, { { name = "app", dir = %q, keys = keys } })
assert(not ok and tostring(err):find("plugin callback limit reached", 1, true), tostring(err))
assert(tostring(err):find("wraith.manager.keys.fallback", 1, true), tostring(err))`, t.TempDir()))
	manifest := r.Manifest()
	if len(manifest.Callbacks) != 505 || len(manifest.Config.Keymaps) != 504 {
		t.Fatalf("overflow retained partial callbacks or keys: %d callbacks, %d keys", len(manifest.Callbacks), len(manifest.Config.Keymaps))
	}
	expected := make(map[string]bool, 504)
	for index := 1; index <= 504; index++ {
		expected[fmt.Sprintf("x%d", index)] = true
	}
	var first string
	for _, binding := range manifest.Config.Keymaps {
		if !expected[binding.Keys] || binding.Mode != "chat.normal" {
			t.Fatalf("overflow replaced an unrelated mapping: %+v", binding)
		}
		delete(expected, binding.Keys)
		if binding.Keys == "x1" {
			first = binding.Action
		}
	}
	managerCommand(t, r, "check", "")
	pending, err := r.Submit(first, "", nil, manifest.Config)
	if err != nil {
		t.Fatal(err)
	}
	result := receiveResult(t, pending)
	if result.Err != nil || len(result.Effects) != 1 || result.Effects[0].Argument != "foreign:1" {
		t.Fatalf("callback saturation broke an existing mapping: %+v", result)
	}
}

// noop cohorts retain normal initialization but keypresses never activate their packages.
func TestManagerKeysNoopDoesNotActivate(t *testing.T) {
	r := openManagerRuntime(t, fmt.Sprintf(`local manager = require("shroud")
local initialized = 0
manager.setup({
	{
		name = "app",
		dir = %q,
		init = function()
			initialized = initialized + 1
		end,
		config = function()
			error("noop activated its package")
		end,
		keys = { { "z", "<Nop>", mode = "chat.normal" } },
	},
})

wraith.commands.create("check", function()
	local row = manager.status().packages[1]
	assert(initialized == 1 and row.managed and not row.loaded)
	assert(wraith.plugins.state("wraith.manager.keys.fallback") == nil)
end)`, t.TempDir()))
	managerCommand(t, r, "check", "")
	for range 3 {
		result := submitManagerKey(t, r)
		if result.Err != nil || result.Manifest != nil || len(result.Effects) != 0 {
			t.Fatalf("noop key activated work: %+v", result)
		}
	}
	managerCommand(t, r, "check", "")
}
