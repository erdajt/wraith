package ui

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/config"
)

const painter = `
local palette = { bg = "#010203", fg = "#fafbfc", muted = "8", accent = "#0a0b0c", second = "5", border = "8", warn = "3" }
wraith.commands.create("paint", function(ctx)
	wraith.theme.register("late", palette)
	wraith.theme.use("late", { save = ctx.argument == "save" })
	assert(wraith.config.get("theme") == "late" and wraith.config.get("themes.late.accent") == "#0a0b0c")
	wraith.notify("painted")
end, "draws in another theme", { arguments = "optional" })
wraith.commands.create("strip", function() wraith.config.set("themes", {}) end)`

// TestAThemeFromACallbackIsDrawnAtOnce while the assistant works, over an open page and whatever was typed meanwhile.
// config.yaml keeps its name when that is asked for, and never the palettes of packages.
func TestAThemeFromACallbackIsDrawnAtOnce(t *testing.T) {
	a := pluginFixture(t, painter)
	if err := config.Save(config.File(a.Paths.Config), a.Config); err != nil {
		t.Fatal(err)
	}
	for _, how := range []string{"", " save"} {
		first := a.Config.Theme
		a.Config.Theme = "nord"
		result := a.runCommand("paint" + how)()
		a.busy, a.popup = true, &menu{Kind: "help", Title: "help"}
		a.Prompt.Set("typed meanwhile" + how)
		a.Update(result)
		if a.Config.Theme != "late" || a.notice != "painted" || !strings.Contains(a.View(), color("#0a0b0c", false)) {
			t.Fatalf("shows %s: %s", a.Config.Theme, a.notice)
		}
		a.busy, a.popup = false, nil

		saved, err := config.LoadDirectory(a.Paths.Config)
		want := first
		if how != "" {
			want = "late"
		}
		if _, there := saved.Themes["late"]; err != nil || saved.Theme != want || there {
			t.Fatalf("config.yaml holds %q, and the palette %t: %v", saved.Theme, there, err)
		}
		a.Config.Theme = first
	}

	// a theme that is only tried out is saved when it is chosen.
	a.Update(a.runCommand("paint")())
	a.runCommand("set theme late")
	if saved, err := config.LoadDirectory(a.Paths.Config); err != nil || saved.Theme != "late" {
		t.Fatalf("config.yaml holds %q: %s: %v", saved.Theme, a.notice, err)
	}

	a.Update(a.runCommand("strip")())
	if len(a.Config.Themes) != 0 {
		t.Fatalf("palettes stayed: %v", a.Config.Themes)
	}
}

// TestAThemeIsNotSavedOverABrokenFile and the one that was shown stays.
func TestAThemeIsNotSavedOverABrokenFile(t *testing.T) {
	a := pluginFixture(t, painter)
	first := a.Config.Theme
	if err := os.WriteFile(config.File(a.Paths.Config), []byte("theme: ["), 0o600); err != nil {
		t.Fatal(err)
	}
	a.Update(a.runCommand("paint save")())
	if a.Config.Theme != first {
		t.Fatalf("shows %s: %s", a.Config.Theme, a.notice)
	}
}

// TestAThemeThatIsNotThereIsToldOnce when the packages are through with loading, and taken back when it comes.
func TestAThemeThatIsNotThereIsToldOnce(t *testing.T) {
	a := pluginFixture(t, `wraith.plugins.required({}, { starting = true })
wraith.commands.create("rest", function() wraith.plugins.required({}) end)`+painter)
	a.Config.Theme = "late"
	if err := a.Config.Validate(); err != nil {
		t.Fatal(err)
	}
	waits := func() {
		a.missingTheme.since = a.missingTheme.since.Add(-time.Minute)
		a.Update(tick(time.Now()))
	}
	a.Update(tick(time.Now()))
	if waits(); strings.Contains(a.notice, "late") {
		t.Fatal("told while a package may still bring it: " + a.notice)
	}

	a.Update(a.runCommand("rest")())
	a.notice = "a package did not load"
	a.Update(tick(time.Now()))
	if strings.Contains(a.notice, "late") {
		t.Fatal("told before the packages had their time: " + a.notice)
	}
	if waits(); !strings.HasPrefix(a.notice, "a package did not load · no theme is called late") || !strings.Contains(untipped(a.notice), "/settings.appearance") {
		t.Fatal("told as " + a.notice)
	}
	if view := a.View(); strings.Contains(view, "8;2;") {
		t.Fatal("not drawn in the terminal's colors")
	}
	a.Update(infoMsg{Model: a.Session.Model, Serial: a.loadSerial})
	if !strings.Contains(a.notice, "late") {
		t.Fatal("a model that loaded took the notice away")
	}
	a.Update(a.runCommand("paint")())
	if a.notice != "painted" || a.missingTheme.said != "" {
		t.Fatal("not taken back: " + a.notice)
	}

	for _, chosen := range []string{"other", "late", `""`} {
		a.runCommand("set theme " + chosen)
		if told := strings.Contains(a.notice, "no theme is called other"); told != (chosen == "other") {
			t.Fatalf("/set theme %s says %s", chosen, a.notice)
		}
	}
	a.notice = ""
	a.runCommand("set theme other")
	a.Update(infoMsg{Model: a.Session.Model, Serial: a.loadSerial, Err: errors.New("no model")})
	for range 3 {
		if waits(); a.notice != "no model" {
			t.Fatal("told again: " + a.notice)
		}
	}
}

// TestAMissingThemeSaysWhereThemesComeFrom to somebody who has none, and names the list only where it has any.
func TestAMissingThemeSaysWhereThemesComeFrom(t *testing.T) {
	a := fixture(t)
	mine := a.Config.Themes
	for _, there := range []bool{false, true} {
		a.Config.Theme, a.Config.Themes, a.notice = "rose-pine", nil, ""
		if there {
			a.Config.Themes = mine
			a.Config.Theme = "late"
		}
		a.sayMissingTheme()
		if !strings.Contains(a.notice, "docs/themes.md") || strings.Contains(a.notice, "/settings.appearance") != there {
			t.Fatal(a.notice)
		}
	}
}

// TestTheSettingsListTheThemesThereAre and none, also when the chosen one is not loaded.
func TestTheSettingsListTheThemesThereAre(t *testing.T) {
	a := fixture(t)
	a.Config.Theme = "gone"
	rows := func() string {
		var all []string
		for _, i := range a.popup.Items {
			all = append(all, i.Label+" "+i.Detail)
		}
		return strings.Join(all, "\n") + "\n"
	}
	if a.runCommand("settings.appearance"); !strings.HasPrefix(rows(), "theme \"gone\" · not loaded\n") {
		t.Fatal(rows())
	}
	a.settingMenu("theme")
	if got := rows(); !strings.HasPrefix(got, "none the colors of your terminal\ncatppuccin-mocha \n") || !strings.HasSuffix(got, "\ngone not loaded\n") || a.popup.Items[a.popup.Index].Label != "gone" {
		t.Fatalf("%s at %d", got, a.popup.Index)
	}

	a.popup.Index = 0
	a.key(tea.KeyMsg{Type: tea.KeyEnter})
	if saved, err := config.LoadDirectory(a.Paths.Config); a.Config.Theme != "" || err != nil || saved.Theme != "" || a.notice != "saved theme = none" {
		t.Fatalf("shows %q: %s: %v", a.Config.Theme, a.notice, err)
	}
	if a.runCommand("settings.appearance"); !strings.HasPrefix(rows(), "theme none · the colors of your terminal\n") {
		t.Fatal(rows())
	}
}

// TestTheLastColorsStayUntilAThemeIsThere while packages load, also behind a reload that waits for the reply. a first
// start has none, and a theme that turns out to be missing is drawn in the terminal's.
func TestTheLastColorsStayUntilAThemeIsThere(t *testing.T) {
	const terminals = "6"
	a := pluginFixture(t, `wraith.plugins.required({}, { starting = true })
wraith.commands.create("rest", function() wraith.plugins.required({}) end)
wraith.commands.create("install", function() wraith.theme.use("late", { save = true }) wraith.action("command.reload") end)`+painter)
	waits := func() string {
		a.Update(tick(time.Now()))
		a.missingTheme.since = a.missingTheme.since.Add(-time.Minute)
		a.Update(tick(time.Now()))
		a.View()
		return a.palette().Accent
	}
	a.Config.Theme = "late"
	if got := waits(); got != terminals {
		t.Fatalf("a first start is drawn in %s", got)
	}

	a.runCommand("set theme nord")
	a.View()
	nord := a.palette().Accent
	a.runCommand("set theme late")
	if got := waits(); got != nord || strings.Contains(a.notice, "no theme is called") {
		t.Fatalf("while packages load it is drawn in %s: %s", got, a.notice)
	}

	a.runCommand("set theme nord")
	a.View()
	a.Update(a.runCommand("rest")())
	a.busy = true
	a.Update(a.runCommand("install")())
	if got := waits(); got != nord || a.Config.Theme != "late" || len(a.deferred) != 1 || strings.Contains(a.notice, "no theme is called") {
		t.Fatalf("behind a waiting reload it is drawn in %s: %s", got, a.notice)
	}
	a.deferred = nil
	if got := waits(); got != terminals || !strings.Contains(a.notice, "no theme is called late") {
		t.Fatalf("a missing theme is drawn in %s: %s", got, a.notice)
	}
	a.runCommand("set theme nord")
	a.View()
	a.runCommand("set theme other")
	if got := a.palette().Accent; got != terminals {
		t.Fatalf("a name nobody has is drawn in %s", got)
	}
}

// TestASavedThemeNamesInitLua when that chooses its own at each start.
func TestASavedThemeNamesInitLua(t *testing.T) {
	const says = "init.lua chooses its own at each start"
	for source, wins := range map[string]bool{`wraith.theme.use("nord")`: true, `wraith.config.setup({ theme = "nord" })`: true, "": false} {
		a := pluginFixture(t, source+`
wraith.commands.create("keep", function() wraith.theme.use("mono", { save = true }) end)
wraith.commands.create("try", function() wraith.theme.use("mono") end)`)
		for command, saves := range map[string]bool{"keep": true, "try": false} {
			a.notice = ""
			a.Update(a.runCommand(command)())
			if strings.Contains(a.notice, says) != (wins && saves) {
				t.Errorf("%q: /%s says %q", source, command, a.notice)
			}
		}
		if a.runCommand("set theme mono"); strings.Contains(a.notice, says) != wins || !strings.HasPrefix(a.notice, "saved theme = mono") {
			t.Errorf("%q: /set says %q", source, a.notice)
		}
	}
}

// TestNoneIsNoTheme as the menus call it, unless a palette has that name.
func TestNoneIsNoTheme(t *testing.T) {
	a := fixture(t)
	if a.runCommand("set theme none"); a.Config.Theme != "" || a.notice != "saved theme = none" {
		t.Fatalf("%q: %s", a.Config.Theme, a.notice)
	}
	a.Config.Themes["none"] = a.Config.Themes["mono"]
	if a.runCommand("set theme none"); a.Config.Theme != "none" {
		t.Fatalf("%q: %s", a.Config.Theme, a.notice)
	}
}
