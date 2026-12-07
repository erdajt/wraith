package plugin

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// TestManagerStartupReadyDoesNotRepeatAcceptedInitCatchup separates early event activation from prior ready delivery.
func TestManagerStartupReadyDoesNotRepeatAcceptedInitCatchup(t *testing.T) {
	source, _ := managerGitFixture(t)
	module := `return {
	setup = function()
		wraith.events.on("ready", function()
			wraith.notify("setup ready")
		end)
	end,
}
`
	if err := os.WriteFile(filepath.Join(source, "plugin.lua"), []byte(module), 0o600); err != nil {
		t.Fatal(err)
	}
	managerGit(t, source, "add", "plugin.lua")
	managerGit(t, source, "commit", "--quiet", "-m", "startup ready fixture")

	directory := t.TempDir()
	r := openManagerRuntime(t, fmt.Sprintf(`local manager = require("shroud")
manager.setup(
	{
		{
			name = "app",
			url = %q,
			main = "plugin",
			opts = {},
			event = "ready",
			init = function()
				wraith.events.on("ready", function()
					wraith.notify("init ready")
				end)
			end,
		},
	},
	{ storage = { root = %q, lockfile = %q } }
)

wraith.commands.create("verify", function()
	local status = manager.status()
	assert(not status.starting and status.pending_actions == 0)
	assert(status.packages[1].loaded)
end)
`, source, filepath.Join(directory, "packages"), filepath.Join(directory, "lock.json")))

	pending, err := r.Submit("", "ready", map[string]any{}, r.Manifest().Config)
	if err != nil {
		t.Fatal(err)
	}
	got := driveManagerStartup(t, r, receiveResult(t, pending), "setup ready")
	if !slices.Equal(got, []string{"init ready", "setup ready"}) {
		t.Fatalf("ready catchup repeated an accepted initialization: %v", got)
	}
	managerCommand(t, r, "verify", "")
}
