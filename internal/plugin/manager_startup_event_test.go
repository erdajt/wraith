package plugin

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// TestManagerStartupReplaysEarlyEventsToOwnedInitAndSetup keeps unrelated nested registrations out of the replay
// cohort.
func TestManagerStartupReplaysEarlyEventsToOwnedInitAndSetup(t *testing.T) {
	source, _ := managerGitFixture(t)
	module := `wraith.events.on("test.early", function(ctx)
	wraith.notify("source:" .. ctx.data.value)
end)
return {
	setup = function()
		wraith.events.on("test.early", function(ctx)
			wraith.notify("setup:" .. ctx.data.value)
		end)
	end,
}
`
	if err := os.WriteFile(filepath.Join(source, "plugin.lua"), []byte(module), 0o600); err != nil {
		t.Fatal(err)
	}
	managerGit(t, source, "add", "plugin.lua")
	managerGit(t, source, "commit", "--quiet", "-m", "event fixture")
	directory := t.TempDir()
	r := openManagerRuntime(t, fmt.Sprintf(`package.preload.outsider = function()
	return {
		setup = function()
			wraith.events.on("test.early", function()
				wraith.notify("outsider")
			end)
		end,
	}
end
local manager = require("shroud")
manager.setup({
	{
		name = "app",
		url = %q,
		main = "plugin",
		opts = {},
		event = function(spec, inherited)
			assert(spec.name == "app" and #inherited == 0)
			return "test.early"
		end,
		init = function()
			wraith.events.on("test.early", function(ctx)
				wraith.notify("init:" .. ctx.data.value)
			end)
			wraith.plugins.load("outsider", {}, { dependency = false })
		end,
	},
}, { storage = { root = %q, lockfile = %q } })
wraith.commands.create("verify", function()
	assert(not manager.status().starting)
	assert(manager.status().packages[1].loaded)
end)
`, source, filepath.Join(directory, "packages"), filepath.Join(directory, "lock.json")))
	pending, err := r.Submit("", "test.early", map[string]any{"data": map[string]any{"value": "original"}}, r.Manifest().Config)
	if err != nil {
		t.Fatal(err)
	}
	result := receiveResult(t, pending)
	if result.Err != nil || result.Manifest == nil {
		t.Fatalf("early event did not retain its cohort: %+v", result)
	}
	if err := r.Acknowledge(result.Revision, true); err != nil {
		t.Fatal(err)
	}
	pending, err = r.Submit("", "ready", nil, r.Manifest().Config)
	if err != nil {
		t.Fatal(err)
	}
	got := driveManagerStartup(t, r, receiveResult(t, pending), "setup:original")
	if !slices.Equal(got, []string{"init:original", "source:original", "setup:original"}) {
		t.Fatalf("early event reached the wrong owners: %v", got)
	}
	managerCommand(t, r, "verify", "")
}
