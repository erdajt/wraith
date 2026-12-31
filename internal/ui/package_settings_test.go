package ui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/config"
	"github.com/erdajt/wraith/internal/plugin"
)

// wide is a package with settings. it says which one changed, and changes one itself.
const wide = `
package.preload.wide = function() return { setup = function(options)
 wraith.settings.define("width", { default = 0.5, description = "how wide it is" })
 wraith.settings.define("mode", { default = "slow", values = { "slow", "fast" }, given = options and options.mode })
 wraith.settings.define("loud", { default = false })
 wraith.settings.define("names", { default = {}, section = "of a later wraith" })
 wraith.settings.define("title", { default = "", section = "terminals" })
 wraith.commands.create("adjust", function(ctx)
  wraith.config.set("packages.wide.width", tonumber(ctx.argument:match("%S+")), { save = ctx.argument:match("save") ~= nil })
 end, "change the width", { arguments = true })
 wraith.events.on("config_changed", function(ctx) wraith.notify("changed " .. table.concat(ctx.data.changed, " ") .. " to " .. wraith.config.get("packages.wide.width")) end)
end } end
wraith.plugins.load("wide"`

// widened is a workspace with that package and a config.yaml that knows some of its values and one of a package that is
// gone.
func widened(t *testing.T, options string) *App {
	t.Helper()
	a := fixture(t)
	a.Config.Packages = map[string]map[string]any{"wide": {"width": 0.7, "witdh": 1.0, "mode": "slow"}, "gone": {"color": "red"}}
	if err := config.Save(config.File(a.Paths.Config), a.Config); err != nil {
		t.Fatal(err)
	}
	loadPlugins(t, a, wide+options+")")
	return a
}

// kept is what config.yaml holds for packages.
func kept(t *testing.T, a *App) map[string]map[string]any {
	t.Helper()
	c, err := config.LoadDirectory(a.Paths.Config)
	if err != nil {
		t.Fatal(err)
	}
	return c.Packages
}

// TestTheUserChoosesTheSettingOfAPackage by hand or from the menu, also while the assistant works, and config.yaml
// keeps only what was chosen.
func TestTheUserChoosesTheSettingOfAPackage(t *testing.T) {
	a := widened(t, "")
	if got := a.Config.Packages["wide"]; got["width"] != 0.7 || got["mode"] != "slow" || got["loud"] != false {
		t.Fatalf("at first %+v", got)
	}
	a.busy = true
	a.runCommand("set packages.wide.mode fast")
	a.runCommand("set packages.wide.width 0.9")
	a.runCommand(`set packages.wide.names ["a", "b"]`)
	a.runCommand("set packages.wide.title 5")
	a.busy = false
	saved := kept(t, a)
	if got := saved["wide"]; got["mode"] != "fast" || got["width"] != 0.9 || got["title"] != "5" || len(got["names"].([]any)) != 2 || saved["gone"]["color"] != "red" {
		t.Fatalf("kept %+v", saved)
	}
	if _, chosen := saved["wide"]["loud"]; chosen {
		t.Fatal("a default nobody chose is kept")
	}

	for value, why := range map[string]string{"mode odd": "one of slow, fast", "width far": "a number", "loud 3": "true or false"} {
		a.runCommand("set packages.wide." + value)
		if !strings.Contains(a.notice, why) {
			t.Errorf("%s: %q", value, a.notice)
		}
	}
	if got := kept(t, a); got["wide"]["mode"] != "fast" || got["wide"]["width"] != 0.9 {
		t.Fatalf("a refused value is kept: %+v", got)
	}

	a.runCommand("settings.packages")
	var rows []string
	for _, i := range a.popup.Items {
		rows = append(rows, i.Label+" "+i.Detail)
	}
	if got := strings.Join(rows, "\n"); !strings.Contains(got, `wide · mode "fast"`) || !strings.Contains(got, "packages.wide.witdh no setting of this package") || strings.Contains(got, "gone") || strings.Contains(got, "title") || !strings.Contains(got, "wide · names") {
		t.Fatal(got)
	}

	// a section holds what packages add to it behind the settings of wraith.
	a.runCommand("settings.terminals")
	if own := a.popup.Items[len(a.popup.Items)-2]; own.Label != "wide · title" || own.Value != "packages.wide.title" || own.Detail != `"5"` {
		t.Fatalf("%+v", a.popup.Items)
	}
	a.settingMenu("packages.wide.loud")
	if a.popup.Kind != "value" || len(a.popup.Items) != 2 || a.popup.Items[0].Value != "packages.wide.loud=true" {
		t.Fatalf("%+v", a.popup)
	}
}

// TestAPackageChangesItsOwnSetting for now or for good, and hears of every change once.
func TestAPackageChangesItsOwnSetting(t *testing.T) {
	a := widened(t, "")
	runWorkspace(t, a, nil, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := settled(ctx, loop, func() bool { return a.workspaceEvents.config != nil }); err != nil {
			return err
		}
		loop(func() tea.Cmd { return a.runCommand("adjust 0.6") })
		if err := settled(ctx, loop, func() bool { return a.notice == "changed packages.wide.width to 0.6" }); err != nil {
			return err
		}
		if got := kept(t, a)["wide"]["width"]; got != 0.7 {
			t.Errorf("kept unasked: %v", got)
		}
		loop(func() tea.Cmd { a.busy = true; return a.runCommand("adjust 0.6 save") })
		if err := settled(ctx, loop, func() bool { return kept(t, a)["wide"]["width"] == 0.6 }); err != nil {
			return err
		}
		loop(func() tea.Cmd { a.busy = false; return a.set("escape_cancels", "false") })
		return settled(ctx, loop, func() bool { return a.notice == "changed escape_cancels to 0.6" })
	})
}

// TestWhatInitLuaGivesAPackageWins until the user chooses otherwise, and the menu says who comes back on reload.
func TestWhatInitLuaGivesAPackageWins(t *testing.T) {
	a := widened(t, `, { mode = "fast" }`)
	if a.Config.Packages["wide"]["mode"] != "fast" {
		t.Fatalf("%+v", a.Config.Packages)
	}
	a.runCommand("settings.packages")
	if i := slices.IndexFunc(a.popup.Items, func(i item) bool { return i.Value == "packages.wide.mode" }); i < 0 || !strings.Contains(a.popup.Items[i].Detail, "init.lua on reload") {
		t.Fatalf("%+v", a.popup.Items)
	}
}

// TestAConfigurationKeepsWhatPackagesAreSetTo while they are not loaded, and refuses what no setting can be.
func TestAConfigurationKeepsWhatPackagesAreSetTo(t *testing.T) {
	a := widened(t, "")
	a.runCommand("bare")
	a.set("tips", "true")
	if got := kept(t, a); got["wide"]["width"] != 0.7 || got["gone"]["color"] != "red" {
		t.Fatalf("%+v", got)
	}
	file := config.File(a.Paths.Config)
	for text, why := range map[string]string{"packages:\n  wide:\n    width: {a: 1}\n": "a list of them", "packages:\n  \"a.b\":\n    width: 1\n": "no name of a setting"} {
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := config.LoadDirectory(a.Paths.Config); err == nil || !strings.Contains(err.Error(), why) {
			t.Errorf("%q: %v", text, err)
		}
	}
}

// TestAPackageLoadedLaterFindsItsSettings also while the assistant works, with what config.yaml says.
func TestAPackageLoadedLaterFindsItsSettings(t *testing.T) {
	a := fixture(t)
	a.Config.Packages = map[string]map[string]any{"wide": {"width": 0.7}}
	loadPlugins(t, a, strings.Replace(wide, `wraith.plugins.load("wide"`, `wraith.commands.create("later", function() wraith.plugins.load("wide") end)`, 1))
	runWorkspace(t, a, nil, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		loop(func() tea.Cmd { a.busy = true; return a.runCommand("later") })
		return settled(ctx, loop, func() bool { return len(a.pluginManifest.Settings) == 5 })
	})
	if got := a.Config.Packages["wide"]; got["width"] != 0.7 || got["mode"] != "slow" || !a.busy {
		t.Fatalf("%+v %q", got, a.notice)
	}
}

// packed is a package of the user that Shroud loads, under a name its settings cannot have as it is.
func packed(t *testing.T, a *App) string {
	t.Helper()
	directory := t.TempDir()
	if err := os.MkdirAll(filepath.Join(directory, "lua", "my"), 0700); err != nil {
		t.Fatal(err)
	}
	source := `return { setup = function(options)
 wraith.settings.define("mode", { default = "slow", values = { "slow", "fast" }, given = options.mode })
end }`
	if err := os.WriteFile(filepath.Join(directory, "lua", "my", "notes.lua"), []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf(`require("shroud").setup({ { name = "my.notes.wraith", dir = %q, main = "my.notes", opts = {}, required = true } })`, directory)
}

// TestAPackageOfShroudHasSettings under the name the user gave it, and no other package may take that name.
func TestAPackageOfShroudHasSettings(t *testing.T) {
	a := fixture(t)
	a.Config.Packages = map[string]map[string]any{"my-notes": {"mode": "fast"}}
	source := packed(t, a)
	for more, wrong := range map[string]string{
		"": "",
		"\npackage.preload.other = function() return { setup = function() end } end\nwraith.plugins.load('other', {}, { name = 'my-notes' })": "is already called my-notes",
	} {
		if err := os.WriteFile(filepath.Join(a.Paths.Config, "init.lua"), []byte(source+more), 0600); err != nil {
			t.Fatal(err)
		}
		runtime, err := LoadPlugin(t.Context(), a.Paths.Config, a.Config, a.Paths)
		if wrong != "" {
			if err == nil || !strings.Contains(err.Error(), wrong) {
				t.Fatalf("%q gave %v", more, err)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		defer runtime.Close()
		m := runtime.Manifest()
		own := slices.DeleteFunc(slices.Clone(m.Settings), func(s plugin.Setting) bool { return s.Package != "my-notes" })
		if len(own) != 1 || own[0].Path() != "packages.my-notes.mode" || m.Config.Packages["my-notes"]["mode"] != "fast" || m.Unready != "" {
			t.Fatalf("%+v %+v %q", own, m.Config.Packages, m.Unready)
		}
	}
}

// TestTakingValuesOutOfTheConfigurationBringsTheDefaultsBack for the package and for the menu.
func TestTakingValuesOutOfTheConfigurationBringsTheDefaultsBack(t *testing.T) {
	a := widened(t, "")
	a.runCommand("set packages.wide.mode fast")
	next, err := config.LoadDirectory(a.Paths.Config)
	if err != nil {
		t.Fatal(err)
	}
	next.Packages = nil
	if a.Config, err = a.mergeYamlEdit(next); err != nil {
		t.Fatal(err)
	}
	if got := a.Config.Packages["wide"]; got["mode"] != "slow" || got["width"] != 0.5 {
		t.Fatalf("%+v", got)
	}
	a.runCommand("settings.packages")
	if a.popup == nil || !strings.Contains(fmt.Sprint(a.popup.Items), "packages.wide.mode") {
		t.Fatalf("%+v", a.popup)
	}
}

// TestASettingChosenMeanwhileIsKept by a callback that began before it, and by packages that were being loaded again.
func TestASettingChosenMeanwhileIsKept(t *testing.T) {
	a := widened(t, "")
	loadPlugins(t, a, wide+")\nwraith.commands.create('hints', function() wraith.config.setup({ tips = false, packages = { wide = { width = 0.2 } } }) end)\nwraith.commands.create('both', function() wraith.config.setup({ packages = { wide = { width = 0.1, size = 3 } } }) end)")
	late := a.runCommand("hints")().(pluginResultMsg)
	wrong := a.runCommand("both")().(pluginResultMsg)
	if a.applyPluginResult(wrong); a.Config.Packages["wide"]["width"] != 0.7 || !strings.Contains(a.notice, "unknown setting: packages.wide.size") {
		t.Fatalf("half of what a callback set was applied: %+v %s", a.Config.Packages["wide"], a.notice)
	}
	a.runCommand("set packages.wide.mode fast")
	a.applyPluginResult(late)
	if got := a.Config.Packages["wide"]; got["mode"] != "fast" || got["width"] != 0.2 || a.Config.Tips {
		t.Fatalf("a callback left %+v tips %t: %s", got, a.Config.Tips, a.notice)
	}

	for name, start := range map[string]func() tea.Cmd{"reload": a.reloadPlugins, "bare": a.dropPackages} {
		a.runCommand("set packages.wide.mode slow")
		a.runCommand("set theme phosphor")
		a.loading, a.popup = false, nil
		loaded := start()
		if loaded == nil {
			t.Fatalf("%s did not start: %s", name, a.notice)
		}
		reply := loaded().(pluginReloadMsg)
		a.runCommand("set packages.wide.mode fast")
		a.runCommand("set theme nord")
		a.finishPluginReload(reply)
		if got := a.Config.Packages["wide"]; got["mode"] != "fast" || a.Config.Theme != "nord" || kept(t, a)["wide"]["mode"] != "fast" {
			t.Fatalf("%s left %+v: %s", name, got, a.notice)
		}

		written := a.Config
		written.Packages = map[string]map[string]any{"wide": {"mode": "fast", "width": 0.3}}
		if err := config.Save(config.File(a.Paths.Config), written); err != nil {
			t.Fatal(err)
		}
		a.loading, a.popup = false, nil
		a.finishPluginReload(start()().(pluginReloadMsg))
		if got := a.Config.Packages["wide"]; got["width"] != 0.3 {
			t.Fatalf("%s did not read what config.yaml says now: %+v", name, got)
		}
	}
}

// TestChoicesMadeBeforeAPackageWasToldAreToldTogether.
func TestChoicesMadeBeforeAPackageWasToldAreToldTogether(t *testing.T) {
	a := widened(t, "")
	a.workspaceEvents.pending = map[string]map[string]any{}
	a.observeConfig()
	for _, chosen := range []string{"mode slow", "width 0.7"} {
		a.runCommand("set packages.wide." + chosen)
		a.observeConfig()
	}
	if told := a.workspaceEvents.pending["config_changed"]["chosen"]; !reflect.DeepEqual(told, []string{"packages.wide.mode", "packages.wide.width"}) {
		t.Fatalf("%v", told)
	}
}
