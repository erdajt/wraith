package plugin

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// own-init require keeps a loading activation guarded and preserves its eventual setup mapping.
func TestManagerKeysPreserveOwnInitSetupMapping(t *testing.T) {
	directory := t.TempDir()
	source := `return {
	setup = function()
		setup_runs = setup_runs + 1
		assert(wraith.plugins.state("wraith.manager.package.self.active") == "loading")
		local ok, err = pcall(wraith.plugins.call, "wraith.manager.runtime", "dispatch_key", "chat.normal\0z", {})
		assert(not ok and tostring(err):find("cohort is not loaded", 1, true), tostring(err))

		wraith.keymap.set("chat.normal", "z", function(ctx)
			wraith.notify("self:" .. ctx.input.count)
		end)
	end,
}`
	if err := os.WriteFile(filepath.Join(directory, "self_key.lua"), []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}

	r := openManagerRuntime(t, fmt.Sprintf(`local manager = require("shroud")
setup_runs = 0
manager.setup({
	{
		name = "self",
		main = "self_key",
		dir = %q,
		opts = {},
		keys = { {
			"z",
			function()
				error("fallback covered setup")
			end,
			mode = "chat.normal",
		} },
		init = function()
			assert(wraith.plugins.state("wraith.manager.keys.fallback") == "loaded")
			assert(type(require("self_key").setup) == "function")
			assert(setup_runs == 1)
		end,
	},
})`, directory))

	result := submitManagerKey(t, r)
	if result.Err != nil || len(result.Effects) != 1 || result.Effects[0].Argument != "self:7" {
		t.Fatalf("own-init activation lost its setup mapping: %+v", result)
	}
	if !strings.HasPrefix(result.Effects[0].Owner, "plugin:wraith.manager.package.self.active:") {
		t.Fatalf("own-init mapping escaped activation ownership: %+v", result.Effects[0])
	}
}

// unrelated init may activate a later contributor before the first contributor initializes.
func TestManagerKeysEstablishFallbackBeforeUnrelatedInit(t *testing.T) {
	first, second, third := t.TempDir(), t.TempDir(), t.TempDir()
	source := `return {
	setup = function()
		wraith.keymap.set("chat.normal", "z", function(ctx)
			wraith.notify("second setup:" .. ctx.input.count)
		end)
	end,
}`
	if err := os.WriteFile(filepath.Join(second, "second_key.lua"), []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}

	r := openManagerRuntime(t, fmt.Sprintf(`local manager = require("shroud")
local first_initialized = false
manager.setup({
	{
		name = "first",
		dir = %q,
		init = function()
			first_initialized = true
		end,
		keys = { {
			"z",
			function()
				error("late fallback covered setup")
			end,
			mode = "chat.normal",
		} },
	},
	{
		name = "second",
		main = "second_key",
		dir = %q,
		opts = {},
		keys = { { "z", mode = "chat.normal" } },
	},
	{
		name = "third",
		dir = %q,
		priority = 1000,
		lazy = true,
		init = function()
			assert(not first_initialized)
			assert(wraith.plugins.state("wraith.manager.keys.fallback") == "loaded")
			assert(type(require("second_key").setup) == "function")
		end,
	},
})

wraith.commands.create("inspect", function()
	assert(first_initialized)
	assert(wraith.plugins.state("wraith.manager.package.second.active") == "loaded")
	assert(wraith.plugins.state("wraith.manager.package.first.active") == nil)
end)`, first, second, third))

	managerCommand(t, r, "inspect", "")
	acceptManagerKey(t, r, submitManagerKey(t, r), true)
	result := submitManagerKey(t, r)
	if result.Err != nil || len(result.Effects) != 1 || result.Effects[0].Argument != "second setup:7" {
		t.Fatalf("later fallback establishment covered an earlier setup: %+v", result)
	}
}

// disabling automatic installation retains a retryable key without invoking its fallback or fetching.
func TestManagerKeysRejectMissingSourceWithoutAutomaticInstallation(t *testing.T) {
	r := openManagerRuntime(t, `local manager = require("shroud")
local initialized, invoked = 0, 0
manager.setup({
	{
		"fixtures/missing-key-source",
		name = "missing",
		init = function()
			initialized = initialized + 1
			assert(wraith.plugins.state("wraith.manager.keys.fallback") == "loaded")
		end,
		keys = { {
			"z",
			function()
				invoked = invoked + 1
			end,
			mode = "chat.normal",
		} },
	},
}, { install = { missing = false } })

wraith.commands.create("inspect", function()
	local status = manager.status()
	assert(initialized == 1 and invoked == 0)
	assert(not status.starting and status.pending_actions == 0 and status.operation == nil)
	assert(status.packages[1].managed and not status.packages[1].loaded and not status.packages[1].installed)
	assert(wraith.plugins.state("wraith.manager.keys.fallback") == "loaded")
end)`)

	placeholder := managerKeyAction(t, r)
	for range 2 {
		result := submitManagerKey(t, r)
		if result.Err == nil || !strings.Contains(result.Err.Error(), "package missing:") || result.Manifest != nil || len(result.Effects) != 0 {
			t.Fatalf("missing source executed or staged installation: %+v", result)
		}
		if managerKeyAction(t, r) != placeholder {
			t.Fatal("missing source lost its retryable placeholder")
		}
		managerCommand(t, r, "inspect", "")
	}
}
