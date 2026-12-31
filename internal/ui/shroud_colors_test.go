package ui

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

// colorsRepository is a git repository that only has themes, each with the accent given.
func colorsRepository(t *testing.T, name string, themes map[string]string) string {
	t.Helper()
	remote := filepath.Join(t.TempDir(), name)
	colorsFolder(t, filepath.Join(remote, "colors"), themes)
	for _, arguments := range [][]string{{"init", "-q", "-b", "main"}, {"add", "."}, {"-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-qm", name}} {
		if out, err := exec.Command("git", append([]string{"-C", remote}, arguments...)...).CombinedOutput(); err != nil {
			t.Fatalf("git: %v\n%s", err, out)
		}
	}
	return remote
}

// TestThemesComeWithTheirPackages installed while wraith runs, and with the first frame of the next start. such a
// package needs nothing but its name, loads nothing and is no error in the page of the manager.
func TestThemesComeWithTheirPackages(t *testing.T) {
	a := fixture(t)
	offline(t, a)
	a.Update(tea.WindowSizeMsg{Width: 140, Height: 44})
	choose := func(a *App) {
		a.Config.Theme, a.Config.Themes = "dusk-moon", nil
		a.Config.Packages = map[string]map[string]any{"shroud": {"added": []any{"file://" + colorsRepository(t, "added.wraith", map[string]string{"added": "#556677"})}}}
	}
	choose(a)
	added := a.Config.Packages
	source := strings.Replace(only("none"), "require(", fmt.Sprintf(`off[#off + 1] = { "file://%s" }
off[#off + 1] = { "file://%s", config = true, priority = 1000 }
require(`, colorsRepository(t, "dusk.wraith", map[string]string{"dusk": "#112233", "dusk-moon": "#223344"}), colorsRepository(t, "dawn.wraith", map[string]string{"dawn": "#334455", "broken": "nonsense"})), 1)
	ready := shipped(t, a, source)
	var page string
	runWorkspace(t, a, ready, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := settled(ctx, loop, func() bool { return a.palette().Accent == "#223344" && !a.pluginManifest.Starting }); err != nil {
			return fmt.Errorf("%w: %s", err, a.notice)
		}
		loop(func() tea.Cmd { return a.runCommand("/shroud") })
		return settled(ctx, loop, func() bool {
			page = ansi.Strip(a.View())
			return strings.Contains(page, "added.wraith")
		})
	})
	for _, name := range []string{"added", "dawn", "dusk"} {
		if !regexp.MustCompile(name + `\.wraith +installed · [0-9a-f]{8} `).MatchString(page) {
			t.Errorf("%s does not read as installed:\n%s", name, page)
		}
	}
	if names := a.themeNames(); !slices.Equal(names, []string{"added", "broken", "dawn", "dusk", "dusk-moon"}) || strings.Contains(page, "failed") {
		t.Fatalf("%v:\n%s", names, page)
	}

	paths := a.Paths
	a = fixture(t)
	a.Paths, a.Config.Theme, a.Config.Themes, a.Config.Packages = paths, "dusk-moon", nil, added
	shipped(t, a, "")
	if got := a.palette().Accent; got != "#223344" || a.pluginManifest.Starting {
		t.Fatalf("the next start is drawn in %s", got)
	}
}

// TestPackagesThatCannotBeFetchedAreToldOnce however many there are, and hold nothing else back.
func TestPackagesThatCannotBeFetchedAreToldOnce(t *testing.T) {
	a := fixture(t)
	offline(t, a)
	source := strings.Replace(only("none"), "require(", fmt.Sprintf(`for index = 1, 6 do off[#off + 1] = { "file://%s/gone" .. index .. ".wraith" } end
off[#off + 1] = { "file://%s" }
local say, said = wraith.notify, {}
wraith.notify = function(text) said[#said + 1] = text end
wraith.commands.create("said", function() say(#said .. " " .. table.concat(said, "|")) end)
require(`, t.TempDir(), colorsRepository(t, "dusk.wraith", map[string]string{"dusk": "#112233"})), 1)
	ready := shipped(t, a, source)
	runWorkspace(t, a, ready, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := settled(ctx, loop, func() bool { return !a.pluginManifest.Starting && slices.Contains(a.themeNames(), "dusk") }); err != nil {
			return fmt.Errorf("%w: %s", err, a.notice)
		}
		loop(func() tea.Cmd { return a.runCommand("/said") })
		return settled(ctx, loop, func() bool { return strings.Contains(a.notice, "package startup") })
	})
	if !strings.HasPrefix(a.notice, "1 package startup: 6 packages could not be fetched, gone1.wraith: ") || !strings.HasSuffix(a.notice, "/shroud cancel") {
		t.Fatal(a.notice)
	}
}
