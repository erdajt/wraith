package plugin

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestManagerStartupReconcilesRejectedDiskPublication removes the origin before retry to rule out a second fetch.
func TestManagerStartupReconcilesRejectedDiskPublication(t *testing.T) {
	source, commit := managerGitFixture(t)
	directory := t.TempDir()
	lockfile := filepath.Join(directory, "lock.json")
	r := openManagerRuntime(t, fmt.Sprintf(`local storage = require("wraith.manager.store")
local create = storage.new
storage.new = function(...)
	local store = create(...)
	local execute = store.execute
	store.execute = function(id, changed, completed)
		return execute(id, changed, function(result)
			if result.state == "installed" then
				wraith.commands.create("disk-published", function() end)
			end
			completed(result)
		end)
	end
	return store
end
local manager = require("shroud")
manager.setup(
	{
		{
			name = "app",
			url = %q,
			lazy = false,
			init = function()
				wraith.notify("initialized")
			end,
			config = function()
				wraith.notify("activated")
			end,
		},
	},
	{ storage = { root = %q, lockfile = %q } }
)
local operation
wraith.commands.create("checkpoint", function()
	operation = manager.status().operation.id
	wraith.notify("checkpoint")
end)
wraith.commands.create("verify", function()
	assert(not manager.status().starting)
	assert(manager.status().operation.id == operation, "retry started another installation")
	local row = manager.status().packages[1]
	assert(row.managed and row.loaded and row.commit == %q)
end)
`, source, filepath.Join(directory, "packages"), lockfile, commit))
	pending, err := r.Submit("", "ready", nil, r.Manifest().Config)
	if err != nil {
		t.Fatal(err)
	}
	rejected := false
	driveManagerStartup(t, r, receiveResult(t, pending), "", func(result Result) bool {
		rejected = slices.ContainsFunc(result.Manifest.Commands, func(command Command) bool {
			return command.Name == "disk-published"
		})
		return rejected
	})
	if !rejected {
		t.Fatal("installation never reached publication")
	}
	data, err := os.ReadFile(lockfile)
	if err != nil || !strings.Contains(string(data), commit) {
		t.Fatalf("installation was not durable before rejection: %s: %v", data, err)
	}
	driveManagerStartup(t, r, submitManagerCommand(t, r, "checkpoint", ""), "checkpoint")
	if err := os.RemoveAll(source); err != nil {
		t.Fatal(err)
	}
	result := submitManagerCommand(t, r, "packages.retry", "")
	got := driveManagerStartup(t, r, result, "activated")
	if !slices.Equal(got, []string{"initialized", "activated"}) {
		t.Fatalf("reconciled startup repeated work: %v", got)
	}
	managerCommand(t, r, "verify", "")
	retried, err := os.ReadFile(lockfile)
	if err != nil || !bytes.Equal(data, retried) {
		t.Fatalf("retry changed the installed lock: %s: %v", retried, err)
	}
}
