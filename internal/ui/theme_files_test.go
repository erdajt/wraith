package ui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/config"
)

// colorsFolder writes themes as files that return a palette with the accent given for each name. an accent that is no
// color is the whole source.
func colorsFolder(t *testing.T, directory string, themes map[string]string) string {
	t.Helper()
	if err := os.MkdirAll(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, accent := range themes {
		source := accent
		if config.ValidColor(accent) {
			source = fmt.Sprintf("return { bg = \"#000000\", fg = \"#ffffff\", muted = \"#888888\", accent = %q, second = \"#445566\", border = \"#333333\", warn = \"#ffaa00\" }\n", accent)
		}
		if err := os.WriteFile(filepath.Join(directory, name+".lua"), []byte(source), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return directory
}

// TestOnlyTheChosenThemeIsRead for the first frame, from the menus and from a package, and one that is broken harms
// nothing until it is chosen.
func TestOnlyTheChosenThemeIsRead(t *testing.T) {
	a := fixture(t)
	a.Config.Theme, a.Config.Themes = "dusk", nil
	own := colorsFolder(t, filepath.Join(a.Paths.Config, "colors"), map[string]string{"dusk": "#112233", "dawn": "#223344", "broken": `return { bg = "#000000" }`})
	loadPlugins(t, a, `wraith.commands.create("dawn", function() wraith.theme.use("dawn", { save = true }) end)`)
	if got := a.palette().Accent; got != "#112233" || len(a.Config.Themes) != 0 {
		t.Fatalf("the first frame is drawn in %s", got)
	}
	a.settingMenu("theme")
	var rows []string
	for _, i := range a.popup.Items {
		rows = append(rows, i.Label+i.Detail)
	}
	if got := strings.Join(rows[1:], " "); got != "broken dawn dusk" || a.popup.Items[a.popup.Index].Label != "dusk" {
		t.Fatalf("the menu has %s", got)
	}
	a.popup = nil

	a.Update(a.runCommand("dawn")())
	if got := a.palette().Accent; got != "#223344" || a.notice != "" && strings.Contains(a.notice, "dawn") {
		t.Fatalf("drawn in %s: %s", got, a.notice)
	}

	const reads = "the theme broken cannot be read"
	a.runCommand("set theme broken")
	if got := a.palette().Accent; got != "6" || !strings.Contains(a.notice, reads) || !strings.Contains(a.notice, "needs bg, fg") || strings.Contains(a.notice, "no theme is called") {
		t.Fatalf("drawn in %s: %s", got, a.notice)
	}
	a.notice = ""
	for range 3 {
		a.missingTheme.since = a.missingTheme.since.Add(-time.Minute)
		if a.Update(tick(time.Now())); a.notice != "" {
			t.Fatal("said again: " + a.notice)
		}
	}

	colorsFolder(t, own, map[string]string{"broken": "#334455"})
	if a.runCommand("set theme broken"); a.palette().Accent != "#334455" || a.notice != "saved theme = broken" {
		t.Fatalf("a mended theme is drawn in %s: %s", a.palette().Accent, a.notice)
	}
}

// TestAThemeComesWithItsFolder without a restart, takes the notice back, and packages hear that there are others.
func TestAThemeComesWithItsFolder(t *testing.T) {
	a := pluginFixture(t, fmt.Sprintf(`wraith.commands.create("come", function() wraith.theme.path(%q, { from = "dusk" }) end)
wraith.events.on("config_changed", function(ctx) wraith.notify("changed " .. table.concat(ctx.data.changed, " ")) end)`,
		colorsFolder(t, t.TempDir(), map[string]string{"dusk": "#112233"})))
	a.Config.Theme = "dusk"
	a.Update(tick(time.Now()))
	a.missingTheme.since = a.missingTheme.since.Add(-time.Minute)
	if a.Update(tick(time.Now())); !strings.Contains(a.notice, "no theme is called dusk") {
		t.Fatal(a.notice)
	}
	runWorkspace(t, a, nil, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		loop(func() tea.Cmd { return a.runCommand("come") })
		if err := settled(ctx, loop, func() bool { return a.notice == "changed themes" }); err != nil {
			return fmt.Errorf("%w: %s", err, a.notice)
		}
		return nil
	})
	if got := a.palette().Accent; got != "#112233" {
		t.Fatalf("drawn in %s", got)
	}
}

// TestAReloadReadsTheThemeAgain from its file and by the name config.yaml has now.
func TestAReloadReadsTheThemeAgain(t *testing.T) {
	a := pluginFixture(t, "")
	names := func(theme string) {
		if err := os.WriteFile(config.File(a.Paths.Config), []byte("version: 7\nauto_start: false\nhost: http://127.0.0.1:1\nmodel: test-model\ntheme: "+theme+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, change := range []struct{ theme, accent string }{{"dusk", "#112233"}, {"dusk", "#223344"}, {"dawn", "#334455"}} {
		colorsFolder(t, filepath.Join(a.Paths.Config, "colors"), map[string]string{change.theme: change.accent})
		names(change.theme)
		a.loading = false
		a.Update(a.runCommand("reload")())
		if got := a.palette().Accent; got != change.accent {
			t.Fatalf("%s is drawn in %s: %s", change.theme, got, a.notice)
		}
	}
}
