package plugin

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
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
wraith.commands.create("repair", function() wraith.fs.mkdir(base .. "/absent") end)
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

	for _, beside := range []string{``, `{ url = "file://" .. base .. "/absent.git", name = "other" }`} {
		r = openShipping(t, `return { setup = function() error("me@home has no such setting, see notes.lua:3:") end }`, beside, ``)
		stands(r, "approval did not load: source 'literal' $value/plugin.lua:1: me@home has no such setting, see notes.lua:3:", false)
		stop := "package gate did not load: "
		if beside != "" {
			stop = "package startup: "
		}
		if told := strings.Join(start(r, stop), "\n"); strings.Count(told, "no such setting") != 1 {
			t.Fatalf("the failure was not told once: %s", told)
		}
		stands(r, "no such setting", false)
	}
	managerCommand(t, r, "cancel", "")
	managerCommand(t, r, "unload", "")
	stands(r, "approval is not loaded", false)
	for code, why := range map[string]string{`error("no such thing")`: "plugin.lua:1: no such thing", `local x = = 1`: "plugin.lua:1: near '='"} {
		r = openShipping(t, code, ``, ``)
		if stands(r, why, false); strings.Contains(r.Manifest().Unready, "manager/") || strings.Contains(r.Manifest().Unready, "module ") {
			t.Fatalf("the reason starts with where shroud was: %s", r.Manifest().Unready)
		}
	}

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

	r = openShipping(t, works, `{ url = "file://" .. base .. "/absent.git", name = "other" }`, ``)
	stands(r, "", false)

	r = openShipping(t, works, `{ dir = base .. "/absent", name = "other" }`, `shipped = { follow = true }`)
	stands(r, "approval did not load: local package directory is missing: other", false)
	start(r, "package startup: ")
	stands(r, "approval did not load: local package directory is missing: other", false)
	managerCommand(t, r, "repair", "")
	driveManagerStartup(t, r, submitManagerCommand(t, r, "shroud", "retry"), "gate is up")
	stands(r, "", false)

	r = openShipping(t, works, `(function()
 require("wraith.manager.store_execute").start = function() wraith.commands.create("left", function() end) error("no process") end
 return {}
end)()`, `shipped = { follow = true }`)
	start(r, "package startup: ")
	stands(r, "no process", false)
	if slices.ContainsFunc(r.Manifest().Commands, func(c Command) bool { return c.Name == "left" }) {
		t.Fatal("an installation that did not start left something behind")
	}

	r = openShipping(t, works, `{ dir = base .. "/absent", name = "own", main = "own", required = true }`, ``)
	stands(r, "own did not load: its directory is missing: ", false)

	r = openShipping(t, works, `{ "gate", enabled = false }`, ``)
	stands(r, "", false)
}
