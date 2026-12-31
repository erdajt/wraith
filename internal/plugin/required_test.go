package plugin

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/erdajt/wraith/internal/config"
)

// requiring is a package manager in init.lua that knows two packages: gate, which loads, and broken, which does not.
const requiring = `
package.preload.gate = function() return { setup = function() wraith.gates.add("approval", function() end) end } end
package.preload.other = function() return { setup = function() wraith.plugins.required({}) end } end
package.preload.keeper = function() return { setup = function() wraith.plugins.required({ { name = "approval", plugin = "gate" } }) end } end
package.preload.broken = function() return { setup = function() error("no such setting") end } end
package.loaded.manager = {}
assert(wraith.capabilities.plugins_required)
for _, name in ipairs({ "gate", "keeper" }) do
 wraith.commands.create("load-" .. name, function() wraith.plugins.load(name) end)
 wraith.commands.create("unload-" .. name, function() wraith.plugins.unload(name) end)
end
wraith.commands.create("installed", function() wraith.plugins.required({ { name = "approval", problem = "no such setting\nstack traceback" } }) end)
`

// openRequiring loads that manager into a host that waits for one.
func openRequiring(t *testing.T, source string, release ...Requirement) (*Runtime, error) {
	t.Helper()
	directory := t.TempDir()
	if err := os.WriteFile(filepath.Join(directory, "init.lua"), []byte(requiring+source), 0o600); err != nil {
		t.Fatal(err)
	}
	r, err := OpenWithOptions(t.Context(), directory, config.Default(), nil, Options{Defaults: []string{"manager"}, Required: release})
	if err == nil {
		t.Cleanup(r.Close)
	}
	return r, err
}

// TestNothingIsReadyWithoutWhatIsRequired says of every way a package can be missing why, and whether to wait for it.
func TestNothingIsReadyWithoutWhatIsRequired(t *testing.T) {
	for source, want := range map[string]struct {
		unready    string
		installing bool
	}{
		``:                              {"the package manager was not set up", false},
		`wraith.plugins.required({})`:   {"", false},
		`wraith.plugins.load("keeper")`: {"approval is not loaded", false},
		`wraith.plugins.required({ { name = "approval", plugin = "gate", installing = true } })`:                                                  {"approval is still being installed", true},
		`wraith.plugins.required({ { name = "approval", problem = "no disk" } })`:                                                                 {"approval did not load: no disk", false},
		`wraith.plugins.required({ { name = "approval", plugin = "gate", problem = "no disk" } })`:                                                {"approval did not load: no disk", false},
		`wraith.plugins.required({ { name = "approval", disabled = true } })`:                                                                     {"", false},
		`wraith.plugins.required({ { name = "approval", installing = true } }) wraith.plugins.required({})`:                                       {"", false},
		`wraith.plugins.required({ { name = "one", disabled = true }, { name = "two", installing = true }, { name = "three", problem = "no" } })`: {"three did not load: no", false},
		`wraith.plugins.required({ { name = "one", installing = true }, { name = "two", installing = true } })`:                                   {"one is still being installed", true},
		`wraith.plugins.load("gate") wraith.plugins.required({ { name = "approval", plugin = "gate", problem = "was slow" } })`:                   {"", false},
		`wraith.plugins.load("gate") wraith.plugins.required({ { name = "approval", plugin = "gate", installing = true } })`:                      {"", false},
	} {
		r, err := openRequiring(t, source)
		if err != nil {
			t.Fatalf("%s: %v", source, err)
		}
		if m := r.Manifest(); m.Installing != want.installing || (m.Unready == "") != (want.unready == "") || !strings.Contains(m.Unready, want.unready) {
			t.Fatalf("%s: %q, installing %t", source, m.Unready, m.Installing)
		}
	}
}

// TestTheManagerSaysWhetherItStillLoads packages nothing waits for, until it declares again.
func TestTheManagerSaysWhetherItStillLoads(t *testing.T) {
	for source, starting := range map[string]bool{
		``: false, `wraith.plugins.required({}, { starting = true })`: true,
		`wraith.plugins.required({}, { starting = true }) wraith.plugins.required({})`: false,
	} {
		r, err := openRequiring(t, source)
		if err != nil {
			t.Fatal(err)
		}
		if m := r.Manifest(); m.Starting != starting {
			t.Errorf("%s: starting %t", source, m.Starting)
		}
	}
}

// TestADeclarationOfRequiredPackagesIsChecked takes no list that says two things at once, and none of a second package.
func TestADeclarationOfRequiredPackagesIsChecked(t *testing.T) {
	for source, want := range map[string]string{
		`wraith.plugins.required({ { plugin = "gate" } })`:                                       "needs a name of its own",
		`wraith.plugins.required({ { name = "a" }, { name = "a" } })`:                            "needs a name of its own",
		`wraith.plugins.required({ { name = "a", disabled = true, installing = true } })`:        "a is disabled",
		`wraith.plugins.required({ { name = "a", disabled = true, plugin = "gate" } })`:          "a is disabled",
		`wraith.plugins.required({ { name = "a", optional = true } })`:                           "optional",
		`wraith.plugins.required({ { name = "a" } }) wraith.plugins.load("other")`:               "another package says which",
		`local l = {} for i = 1, 129 do l[i] = { name = "a"..i } end wraith.plugins.required(l)`: "exceed 128",
	} {
		if _, err := openRequiring(t, source); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%s: %v", source, err)
		}
	}
}

// TestReadinessFollowsWhatIsLoaded looks again after every change of a running configuration, and not at one the host
// did not take.
func TestReadinessFollowsWhatIsLoaded(t *testing.T) {
	r, err := openRequiring(t, `wraith.plugins.load("keeper")`)
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct {
		command string
		taken   bool
		want    string
	}{
		{"load-gate", false, "approval is not loaded"},
		{"load-gate", true, ""},
		{"unload-gate", false, ""},
		{"unload-gate", true, "approval is not loaded"},
		{"load-gate", true, ""},
		{"unload-keeper", true, "the package manager was not set up"},
		{"installed", false, "the package manager was not set up"},
		{"unload-gate", true, "the package manager was not set up"},
		{"installed", true, "approval did not load: no such setting"},
	} {
		result := submitManagerCommand(t, r, step.command, "")
		if result.Err != nil || result.Manifest == nil {
			t.Fatalf("%s: %+v", step.command, result)
		}
		if err := r.Acknowledge(result.Revision, step.taken); err != nil {
			t.Fatal(err)
		}
		if m := r.Manifest(); (m.Unready == "") != (step.want == "") || !strings.HasSuffix(m.Unready, step.want) {
			t.Fatalf("%s: %q", step.command, m.Unready)
		}
	}
}

// TestTheReleaseSaysWhatIsRequired takes no silence of a package manager about it, and no package without its gates
// or its private values.
func TestTheReleaseSaysWhatIsRequired(t *testing.T) {
	const known = `wraith.plugins.required({ { name = "approval", plugin = "gate" } }) `
	needed := Requirement{Name: "approval", Gates: []string{"approval"}}
	broken := Requirement{Name: "approval", Problem: "the checkout was changed"}
	provider := Requirement{Name: "approval", Standins: true}
	for source, want := range map[string]struct {
		release Requirement
		unready string
	}{
		`wraith.plugins.required({})`:          {needed, "approval is required and was left out"},
		`wraith.plugins.required({ }) `:        {broken, "approval did not load: the checkout was changed"},
		known:                                  {needed, "approval is not loaded"},
		known + `wraith.plugins.load("gate")`:  {needed, ""},
		known + `wraith.plugins.load("gate") `: {Requirement{Name: "approval", Gates: []string{"approval", "scope"}}, "approval did not register its scope check"},
		known + `package.preload.gate = function() return { setup = function() end } end wraith.plugins.load("gate") wraith.gates.add("approval", function() end)`: {needed, "approval did not register its approval check"},
		`wraith.plugins.required({ { name = "approval", disabled = true } })`:                                                                                      {needed, ""},
		known + `wraith.plugins.load("gate")  `:                                       {provider, "approval does not say what the private values are"},
		known + `wraith.plugins.load("gate") wraith.standins.provide(function() end)`: {provider, "approval does not say what the private values are"},
		known + `package.preload.gate = function() return { setup = function() wraith.standins.provide(function() end) end } end wraith.plugins.load("gate")`: {provider, ""},
	} {
		r, err := openRequiring(t, source, want.release)
		if err != nil {
			t.Fatalf("%s: %v", source, err)
		}
		if got := r.Manifest().Unready; got != want.unready {
			t.Fatalf("%s: %q", source, got)
		}
	}
}

// TestAPackageThatTakesTooLongIsNamed says which one used up the time init.lua has.
func TestAPackageThatTakesTooLongIsNamed(t *testing.T) {
	t.Parallel()
	_, err := openRequiring(t, `package.preload.slow = function() return { setup = function() while true do end end } end
pcall(wraith.plugins.load, "slow")`)
	if err == nil || !strings.HasPrefix(err.Error(), "slow took too long to load: ") {
		t.Fatalf("%v", err)
	}

	options := managerOptions(t)
	options.Defaults = []string{"wraith.manager"}
	slow := t.TempDir()
	if err := os.WriteFile(filepath.Join(slow, "slow.lua"), []byte(`return { setup = function() while true do end end }`), 0o600); err != nil {
		t.Fatal(err)
	}
	options.Official = []OfficialPackage{{Name: "slow", Source: "https://example.com/slow.git", Directory: slow, Module: "slow", Required: true}}
	r, err := OpenWithOptions(t.Context(), t.TempDir(), config.Default(), nil, options)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Close)
	if got := r.Manifest().Unready; !strings.Contains(got, "package.slow.active took too long to load: ") {
		t.Fatalf("%q", got)
	}
}
