package plugin

import (
	"fmt"
	"path/filepath"
	"slices"
	"testing"
)

// TestManagerKeysSurvivePartialStartupCancellation retains placeholders after accepted init and cancels old receipts.
func TestManagerKeysSurvivePartialStartupCancellation(t *testing.T) {
	source, _ := managerGitFixture(t)
	directory := t.TempDir()
	r := openManagerRuntime(t, fmt.Sprintf(`local manager = require("shroud")
local first_loaded, second_loaded = false, false
manager.setup({
	{
		name = "first",
		url = %q,
		keys = { {
			"z",
			function()
				error("fallback ran before replay")
			end,
			mode = "chat.normal",
		} },
		init = function()
			wraith.commands.create("first-init", function() end)
			wraith.keymap.set("chat.normal", "z", function()
				error("init bypassed cohort")
			end)
		end,
		config = function()
			first_loaded = true
		end,
	},
	{
		name = "second",
		url = %q,
		keys = { { "z", mode = "chat.normal" } },
		init = function()
			wraith.commands.create("second-init", function() end)
		end,
		config = function()
			second_loaded = true
		end,
	},
}, { storage = { root = %q, lockfile = %q } })
wraith.commands.create("verify-paused", function()
	assert(wraith.plugins.state("wraith.manager.keys.fallback") == "loaded")
	assert(wraith.plugins.state("wraith.manager.package.first.init") == "loaded")
	assert(wraith.plugins.state("wraith.manager.package.second.init") == nil)
	assert(not first_loaded and not second_loaded)
	assert(manager.status().starting and manager.status().pending_actions == 1)
end)
wraith.commands.create("verify-cancelled", function()
	assert(not manager.status().starting and manager.status().pending_actions == 0)
	assert(not first_loaded and not second_loaded)
end)
wraith.commands.create("verify-loaded", function()
	assert(first_loaded and second_loaded)
	assert(manager.status().pending_actions == 0)
end)
`, source, source, filepath.Join(directory, "packages"), filepath.Join(directory, "lock.json")))

	queued := submitManagerKey(t, r)
	if queued.Err != nil || queued.Manifest == nil {
		t.Fatalf("startup key was not retained: %+v", queued)
	}
	if err := r.Acknowledge(queued.Revision, true); err != nil {
		t.Fatal(err)
	}
	paused := false
	driveManagerStartup(t, r, submitManagerCommand(t, r, "packages.retry", ""), "", func(result Result) bool {
		paused = slices.ContainsFunc(result.Manifest.Commands, func(command Command) bool {
			return command.Name == "second-init"
		})
		return paused
	})
	if !paused {
		t.Fatal("startup did not reach the second init publication")
	}
	managerCommand(t, r, "verify-paused", "")

	cancelled := managerCommand(t, r, "packages.cancel", "")
	for _, effect := range cancelled.Effects {
		if effect.Name == "keymap.replay" || effect.Name == "resource.activate" {
			t.Fatalf("cancellation resumed work: %+v", effect)
		}
	}
	managerCommand(t, r, "verify-cancelled", "")
	acceptManagerKey(t, r, submitManagerKey(t, r), true)
	managerCommand(t, r, "verify-loaded", "")
}
