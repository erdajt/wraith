package plugin

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestManagerStartupFreezesInstallPolicyBeforeImports keeps callbacks from changing automatic installation policy.
func TestManagerStartupFreezesInstallPolicyBeforeImports(t *testing.T) {
	for _, test := range []struct {
		name    string
		missing bool
		mutate  bool
	}{
		{name: "disabled"},
		{name: "disabled import mutation", mutate: true},
		{name: "enabled import mutation", missing: true, mutate: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			directory := t.TempDir()
			root, lockfile := filepath.Join(directory, "packages"), filepath.Join(directory, "lock.json")
			initialized := 1
			if test.missing {
				initialized = 0
			}
			r := openManagerRuntime(t, fmt.Sprintf(`
local manager = require("shroud")
local options = { install = { missing = %t }, storage = { root = %q, lockfile = %q } }
local initialized = 0
package.preload.startup_specs = function()
	if %t then
		options.install.missing = not options.install.missing
	end
	return {
		{
			name = "app",
			url = %q,
			lazy = true,
			init = function()
				initialized = initialized + 1
			end,
		},
	}
end
manager.setup({ { import = "startup_specs" } }, options)
wraith.commands.create("verify", function()
	local status = manager.status()
	assert(status.starting == %t)
	assert(status.operation == nil and not status.packages[1].installed)
	assert(initialized == %d)
	assert(status.packages[1].managed == %t)
end)
`, test.missing, root, lockfile, test.mutate, filepath.Join(directory, "missing.git"), test.missing, initialized, !test.missing))
			managerCommand(t, r, "verify", "")
			if len(r.Manifest().Resources) != 0 {
				t.Fatal("configuration reserved an installation resource")
			}
			if !test.missing {
				pending, err := r.Submit("", "ready", nil, r.Manifest().Config)
				if err != nil {
					t.Fatal(err)
				}
				drainManagerEvents(t, r, receiveResult(t, pending))
				managerCommand(t, r, "verify", "")
			}
			for _, path := range []string{root, lockfile} {
				if _, err := os.Stat(path); !os.IsNotExist(err) {
					t.Fatalf("policy validation changed storage %s: %v", path, err)
				}
			}
		})
	}
}

// TestManagerStartupRejectsDependencyIntentBeforeResources validates the locked dependency closure before installation.
func TestManagerStartupRejectsDependencyIntentBeforeResources(t *testing.T) {
	for _, mismatch := range []string{"pin", "selector"} {
		t.Run(mismatch, func(t *testing.T) {
			directory := t.TempDir()
			root, lockfile := filepath.Join(directory, "packages"), filepath.Join(directory, "lock.json")
			dependency := filepath.Join(directory, "dependency.git")
			selector := map[string]string{"kind": "head"}
			if mismatch == "selector" {
				selector = map[string]string{"kind": "branch", "value": "old"}
			}
			lock, err := json.Marshal(map[string]any{
				"version": 1, "generation": "before",
				"packages": map[string]any{"dependency": map[string]any{
					"source":   map[string]string{"kind": "git", "url": dependency},
					"selector": selector, "pin": false, "commit": strings.Repeat("a", 40),
				}},
			})
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(lockfile, lock, 0o600); err != nil {
				t.Fatal(err)
			}
			r := openManagerRuntime(t, fmt.Sprintf(`
local manager = require("shroud")
manager.setup({
	{
		name = "app",
		url = %q,
		lazy = true,
		dependencies = { { name = "dependency", url = %q, pin = %t } },
		init = function()
			error("init ran before eligibility")
		end,
	},
}, { storage = { root = %q, lockfile = %q } })
wraith.commands.create("wake", function()
	manager.retry()
end)
wraith.commands.create("verify", function()
	local status = manager.status()
	assert(status.starting and status.operation == nil)
	for _, row in ipairs(status.packages) do
		assert(not row.managed)
	end
end)
`, filepath.Join(directory, "app.git"), dependency, mismatch == "pin", root, lockfile))
			result := startupControllerStep(t, r, startupControllerSchedule(t, r, ""))
			if result.Err != nil || result.Manifest == nil || result.Manifest.Starting || len(result.Effects) != 1 || !strings.Contains(result.Effects[0].Argument, mismatch+" changed") {
				t.Fatalf("invalid dependency started work: %+v", result)
			}
			if err := r.Acknowledge(result.Revision, true); err != nil {
				t.Fatal(err)
			}
			managerCommand(t, r, "verify", "")
			if len(r.Manifest().Resources) != 0 {
				t.Fatal("invalid dependency reserved installation resources")
			}
			if _, err := os.Stat(root); !os.IsNotExist(err) {
				t.Fatalf("invalid dependency created managed storage: %v", err)
			}
			after, err := os.ReadFile(lockfile)
			if err != nil || string(after) != string(lock) {
				t.Fatalf("invalid dependency changed lock baseline: %v", err)
			}
		})
	}
}

// TestManagerStartupWaitsForLocalDirectoryRepair pauses initialization without fetching local sources.
func TestManagerStartupWaitsForLocalDirectoryRepair(t *testing.T) {
	directory := t.TempDir()
	local := filepath.Join(directory, "local")
	root, lockfile := filepath.Join(directory, "packages"), filepath.Join(directory, "lock.json")
	r := openManagerRuntime(t, fmt.Sprintf(`
local manager = require("shroud")
local initialized = 0
manager.setup(
	{ {
		name = "app",
		dir = %q,
		lazy = true,
		init = function()
			initialized = initialized + 1
		end,
	} },
	{ storage = { root = %q, lockfile = %q } }
)
wraith.commands.create("wake", function()
	manager.retry()
end)
wraith.commands.create("load", function()
	manager.load("app")
end)
wraith.commands.create("verify", function(ctx)
	local repaired = ctx.argument == "repaired"
	local status = manager.status()
	assert(status.starting == not repaired and status.operation == nil)
	assert(status.packages[1].managed == repaired)
	assert(status.packages[1].installed == repaired)
	assert(initialized == (repaired and 1 or 0))
end)
`, local, root, lockfile))
	managerCommand(t, r, "verify", "")
	load := submitManagerCommand(t, r, "load", "")
	if load.Err == nil || !strings.Contains(load.Err.Error(), "local package directory is missing: "+local) || load.Manifest != nil || len(load.Effects) != 0 {
		t.Fatalf("local load lost its path diagnostic: %+v", load)
	}
	step := startupControllerStep(t, r, startupControllerSchedule(t, r, ""))
	if step.Err != nil || step.Manifest == nil || step.Manifest.Starting || len(step.Effects) != 1 || !strings.Contains(step.Effects[0].Argument, "local package directory is missing: app") {
		t.Fatalf("missing local source started work: %+v", step)
	}
	if err := r.Acknowledge(step.Revision, true); err != nil {
		t.Fatal(err)
	}
	managerCommand(t, r, "verify", "")
	if err := os.Mkdir(local, 0o700); err != nil {
		t.Fatal(err)
	}
	drainManagerEvents(t, r, submitManagerCommand(t, r, "shroud", "retry"))
	managerCommand(t, r, "verify", "repaired")
	if len(r.Manifest().Resources) != 0 {
		t.Fatal("local directory repair reserved installation resources")
	}
	for _, path := range []string{root, lockfile} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("local directory repair changed managed storage %s: %v", path, err)
		}
	}
}
