package plugin

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/erdajt/wraith/internal/config"
)

// TestASettingIsChecked when it is defined and when it is set, and belongs to a package.
func TestASettingIsChecked(t *testing.T) {
	inside := func(body string) string {
		return `package.preload.wide = function() return { setup = function() ` + body + ` end } end wraith.plugins.load("wide")`
	}
	const mode = `wraith.settings.define("mode", { default = "slow", values = { "slow", "fast" } }) `
	for source, why := range map[string]string{
		inside(mode): "",
		inside(mode) + ` wraith.config.setup({ packages = { wide = { mode = "fast" }, later = { any = 1 } } })`:                                          "",
		inside(mode) + ` wraith.config.set("packages.wide", { other = 1 }) assert(wraith.config.get("packages.wide.mode") == "slow")`:                    "",
		inside(mode + `wraith.config.set("packages.wide.mode", "fast")`):                                                                                 "",
		`wraith.settings.define("mode", { default = "slow" })`:                                                                                           "a name of its own",
		inside(`wraith.settings.define("a.b", { default = 1 })`):                                                                                         "a setting has a name of lowercase",
		`package.preload["my.wide"] = function() return { setup = function() ` + mode + ` end } end wraith.plugins.load("my.wide")`:                      "a name of its own",
		`package.preload["my.wide"] = function() return { setup = function() ` + mode + ` end } end wraith.plugins.load("my.wide", {}, { name = "My" })`: "plugin load options",
		inside(`wraith.settings.define("mode", {})`):                                                                                                     "needs a default",
		inside(`wraith.settings.define("mode", { default = "odd", values = { "slow" } })`):                                                               "one of slow",
		inside(`wraith.settings.define("mode", { default = { a = 1 } })`):                                                                                "a list of them",
		inside(`wraith.settings.define("mode", { default = 1, check = 1 })`):                                                                             "unknown option",
		inside(`wraith.settings.define("mode", { default = 1, given = "x" })`):                                                                           "a number",
		inside(mode + `wraith.config.set("packages.wide.mode", "odd")`):                                                                                  "one of slow, fast",
		inside(mode + `wraith.config.set("packages.wide.other", 1)`):                                                                                     "unknown setting",
		inside(mode + `wraith.config.set("packages.wide.mode", "fast", { save = true })`):                                                                "from a callback",
		inside(mode + `wraith.config.set("tips", true, { save = true })`):                                                                                "only the settings of packages",
		inside(mode) + ` wraith.config.setup({ packages = { wide = { mode = "odd" } } })`:                                                                "one of slow, fast",
		`wraith.config.setup({ packages = { wide = { mode = "odd" } } }) ` + inside(mode):                                                                "one of slow, fast",
	} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "init.lua"), []byte(source), 0600); err != nil {
			t.Fatal(err)
		}
		r, err := openAt(t.Context(), dir, config.Default(), nil)
		if err == nil {
			r.Close()
		}
		if (err == nil) != (why == "") || err != nil && !strings.Contains(err.Error(), why) {
			t.Errorf("%s\n%v", source, err)
		}
	}
}

// TestASettingGoesWithItsPackage and its value stays for when it comes back.
func TestASettingGoesWithItsPackage(t *testing.T) {
	r := openTestRuntime(t, `package.preload.wide = function() return { setup = function()
 wraith.settings.define("mode", { default = "slow" })
end } end
wraith.plugins.load("wide")
wraith.config.set("packages.wide.mode", "mine")
wraith.commands.create("drop", function() wraith.plugins.unload("wide") end)`)
	if got := r.Manifest().Settings; len(got) != 1 || got[0].Path() != "packages.wide.mode" {
		t.Fatalf("%+v", got)
	}
	pending, err := r.Submit(r.Manifest().Commands[0].Callback, "", nil, r.Manifest().Config)
	if err != nil {
		t.Fatal(err)
	}
	result := receiveResult(t, pending)
	if result.Err != nil || len(result.Manifest.Settings) != 0 || result.Manifest.Config.Packages["wide"]["mode"] != "mine" {
		t.Fatalf("%v %+v", result.Err, result.Manifest)
	}
}
