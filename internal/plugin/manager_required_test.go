package plugin

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// openShipping sets Shroud up with one package the release requires, which has to be fetched from a repository
// that holds code, and which the caller may declare again.
func openShipping(t *testing.T, code, specs, options string) *Runtime {
	t.Helper()
	source, _ := managerGitFixture(t)
	if err := os.WriteFile(filepath.Join(source, "plugin.lua"), []byte(code), 0o600); err != nil {
		t.Fatal(err)
	}
	managerGit(t, source, "commit", "--quiet", "-am", "required fixture")
	remote := filepath.Join(t.TempDir(), "gate.git")
	managerGit(t, source, "clone", "--quiet", "--bare", source, remote)

	host := managerOptions(t)
	host.Official = []OfficialPackage{{Name: "approval", Source: "file://" + remote, Directory: source, Module: "plugin", Required: true}}
	host.Defaults = []string{"wraith.manager"}
	host.Required = []Requirement{{Name: "approval", Gates: []string{"approval"}}}
	directory := t.TempDir()
	return openManagerRuntime(t, fmt.Sprintf(`local manager = require("shroud")
local base, remote = %q, %q
manager.setup({ %s }, { storage = { root = base .. "/packages", lockfile = base .. "/lock.json" }, %s })
wraith.commands.create("cancel", function() manager.cancel() end)
wraith.commands.create("unload", function() manager.unload("gate") end)
wraith.commands.create("load", function() manager.load("gate") end)
`, directory, remote, specs, options), host)
}

// TestARequiredPackageIsWaitedFor follows one from the start until it is loaded, fails, is cancelled or is unloaded.
func TestARequiredPackageIsWaitedFor(t *testing.T) {
	const works = `return { setup = function() pcall(wraith.notify, "gate is up") wraith.gates.add("approval", function() end) end }`
	stands := func(r *Runtime, want string, installing bool) {
		t.Helper()
		manifest := r.Manifest()
		if (want == "") != (manifest.Unready == "") || !strings.Contains(manifest.Unready, want) || manifest.Installing != installing {
			t.Fatalf("%q, installing %t, want %q, %t", manifest.Unready, manifest.Installing, want, installing)
		}
	}
	start := func(r *Runtime, stop string) []string {
		t.Helper()
		pending, err := r.Submit("", "ready", nil, r.Manifest().Config)
		if err != nil {
			t.Fatal(err)
		}
		return driveManagerStartup(t, r, receiveResult(t, pending), stop)
	}

	r := openShipping(t, works, ``, ``)
	stands(r, "", false)
	managerCommand(t, r, "unload", "")
	stands(r, "approval is not loaded", false)
	managerCommand(t, r, "load", "")
	stands(r, "", false)

	r = openShipping(t, `return { setup = function() end }`, ``, ``)
	stands(r, "approval did not register its approval check", false)
	r = openShipping(t, `return {}`, `{ "gate", config = function() end }`, ``)
	stands(r, "approval did not register its approval check", false)

	r = openShipping(t, `return { setup = function() error("no such setting") end }`, ``, ``)
	stands(r, "approval did not load: setup: ", false)
	stands(r, "no such setting", false)
	managerCommand(t, r, "unload", "")
	stands(r, "approval is not loaded", false)

	r = openShipping(t, works, ``, `shipped = { follow = true }`)
	stands(r, "approval is still being installed", true)
	start(r, "gate is up")
	stands(r, "", false)

	r = openShipping(t, works, ``, `shipped = { follow = true }`)
	managerCommand(t, r, "cancel", "")
	stands(r, "approval did not load: it is not installed", false)

	r = openShipping(t, works, ``, `shipped = { follow = true }, install = { missing = false }`)
	stands(r, "approval did not load: it is not installed", false)

	r = openShipping(t, works, `{ "gate", dependencies = { { url = "file://" .. base .. "/absent.git", name = "absent" } } }`, ``)
	stands(r, "approval is still being installed", true)
	start(r, "package startup: ")
	stands(r, "approval did not load: exit status 128: ", false)

	r = openShipping(t, works, `{ "gate", enabled = false }`, ``)
	stands(r, "", false)
}
