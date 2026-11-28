package plugin

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// TestManagerCancelStopsRetainedActionsAndManualInstallation cancels both forms of work after startup finishes.
func TestManagerCancelStopsRetainedActionsAndManualInstallation(t *testing.T) {
	source, _ := managerGitFixture(t)
	module := `return {
	setup = function()
		wraith.commands.create("active-marker", function() end)
		wraith.commands.create("hello", function()
			error("cancelled action ran")
		end)
	end,
}
`
	if err := os.WriteFile(filepath.Join(source, "plugin.lua"), []byte(module), 0o600); err != nil {
		t.Fatal(err)
	}
	managerGit(t, source, "add", "plugin.lua")
	managerGit(t, source, "commit", "--quiet", "-m", "cancel fixture")

	directory := t.TempDir()
	r := openManagerRuntime(t, fmt.Sprintf(`local storage = require("wraith.manager.store")
local create = storage.new
local cancelled_busy = false

storage.new = function(...)
	local store = create(...)
	local cancel = store.cancel
	store.cancel = function(id)
		cancelled_busy = cancelled_busy or store.busy()
		return cancel(id)
	end
	return store
end

local manager = require("shroud")
manager.setup(
	{ {
		name = "app",
		url = %q,
		main = "plugin",
		opts = {},
		cmd = "hello",
	} },
	{ storage = { root = %q, lockfile = %q } }
)

wraith.commands.create("manual", function()
	local status = manager.status()
	assert(not status.starting and status.pending_actions == 1)
	manager.update("app")
end)
wraith.commands.create("verify", function()
	assert(cancelled_busy, "physical operation was not cancelled")
	assert(manager.status().pending_actions == 0)
end)
`, source, filepath.Join(directory, "packages"), filepath.Join(directory, "lock.json")))

	queued := submitManagerCommand(t, r, "hello", "")
	if queued.Err != nil || queued.Manifest == nil {
		t.Fatalf("early action was not queued: %+v", queued)
	}
	if err := r.Acknowledge(queued.Revision, true); err != nil {
		t.Fatal(err)
	}
	pending, err := r.Submit("", "ready", nil, r.Manifest().Config)
	if err != nil {
		t.Fatal(err)
	}
	rejected := false
	driveManagerStartup(t, r, receiveResult(t, pending), "", func(result Result) bool {
		rejected = slices.ContainsFunc(result.Manifest.Commands, func(command Command) bool {
			return command.Name == "active-marker"
		})
		return rejected
	})
	if !rejected {
		t.Fatal("startup did not reach queued action activation")
	}

	manual := submitManagerCommand(t, r, "manual", "")
	if manual.Err != nil || !slices.ContainsFunc(manual.Effects, func(effect Effect) bool {
		return effect.Name == "resource.activate"
	}) {
		t.Fatalf("manual installation was not reserved: %+v", manual)
	}
	if manual.Manifest != nil {
		if err := r.Acknowledge(manual.Revision, true); err != nil {
			t.Fatal(err)
		}
	}

	cancelled := submitManagerCommand(t, r, "packages.cancel", "")
	if cancelled.Err != nil || cancelled.Manifest == nil {
		t.Fatalf("combined cancellation failed: %+v", cancelled)
	}
	if err := r.Acknowledge(cancelled.Revision, true); err != nil {
		t.Fatal(err)
	}
	managerCommand(t, r, "verify", "")
}
