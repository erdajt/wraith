package ui

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"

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
		if err != nil || saved.Theme != want || len(saved.Themes) != 0 {
			t.Fatalf("config.yaml holds %q and %v: %v", saved.Theme, saved.Themes, err)
		}
		a.Config.Theme = first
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
	if waits(); !strings.HasPrefix(a.notice, "a package did not load · no theme is called late") || !strings.Contains(untipped(a.notice), "/theme") {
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
