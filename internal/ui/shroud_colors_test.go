package ui

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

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

// slowGit puts a git first in the path that notes what it fetches and waits before it fetches a slow one.
func slowGit(t *testing.T) (fetched func() []string) {
	t.Helper()
	folder, real := t.TempDir(), ""
	if path, err := exec.LookPath("git"); err != nil {
		t.Fatal(err)
	} else {
		real = path
	}
	log := filepath.Join(folder, "log")
	script := fmt.Sprintf("#!/bin/sh\ncase \"$*\" in *slow*' fetch '*) sleep 1;; esac\ncase \"$*\" in *' remote add origin '*) echo \"$*\" >> '%s';; esac\nexec '%s' \"$@\"\n", log, real)
	if err := os.WriteFile(filepath.Join(folder, "git"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", folder+":"+os.Getenv("PATH"))
	return func() (names []string) {
		data, _ := os.ReadFile(log)
		for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
			names = append(names, strings.TrimSuffix(filepath.Base(line), ".wraith"))
		}
		slices.Sort(names)
		return names
	}
}

// privateFiles are those of installations that are in the folders of the configuration and of the packages.
func privateFiles(t *testing.T, a *App) (names []string) {
	t.Helper()
	for _, pattern := range []string{a.Paths.Config + "/.wraith-[bc]*", a.Paths.Data + "/packages/staging/*"} {
		found, err := filepath.Glob(pattern)
		if err != nil {
			t.Fatal(err)
		}
		for _, path := range found {
			names = append(names, filepath.Base(path))
		}
	}
	return names
}

// TestPackagesThatCannotBeFetchedAreToldOnce however many there are. the others are fetched once and installed, and no
// private file is left, not even of a start that was killed long ago.
func TestPackagesThatCannotBeFetchedAreToldOnce(t *testing.T) {
	fetched := slowGit(t)
	a := fixture(t)
	offline(t, a)
	staging := filepath.Join(a.Paths.Data, "packages", "staging")
	if err := os.MkdirAll(filepath.Join(staging, "txn.abcdEFG1", "gone"), 0o700); err != nil {
		t.Fatal(err)
	}
	long := time.Now().Add(-25 * time.Hour)
	for name, when := range map[string]time.Time{
		a.Paths.Config + "/.wraith-baseline.abcdEFG1":  long,
		a.Paths.Config + "/.wraith-candidate.abcdEFG1": long,
		a.Paths.Config + "/.wraith-candidate.busyEFG1": time.Now(),
		a.Paths.Config + "/.wraith-candidate.mine":     long,
		staging + "/txn.abcdEFG1":                      long,
	} {
		if !strings.Contains(name, "txn") {
			if err := os.WriteFile(name, nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Chtimes(name, when, when); err != nil {
			t.Fatal(err)
		}
	}
	source := strings.Replace(only("none"), "require(", fmt.Sprintf(`for index = 1, 6 do off[#off + 1] = { "file://%s/gone" .. index .. ".wraith" } end
off[#off + 1] = { "file://%s" }
off[#off + 1] = { "file://%s" }
local say, said = wraith.notify, {}
wraith.notify = function(text) said[#said + 1] = text end
wraith.commands.create("said", function() say(#said .. " " .. table.concat(said, "|")) end)
require(`, t.TempDir(), colorsRepository(t, "dusk.wraith", map[string]string{"dusk": "#112233"}), colorsRepository(t, "dawn.wraith", map[string]string{"dawn": "#112233"})), 1)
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
	if names := fetched(); !slices.Equal(names, []string{"dawn", "dusk"}) {
		t.Fatalf("fetched %v", names)
	}
	if left := privateFiles(t, a); !slices.Equal(left, []string{".wraith-candidate.busyEFG1", ".wraith-candidate.mine"}) {
		t.Fatalf("left %v", left)
	}

	// a start on which nothing can be fetched leaves nothing either.
	b := fixture(t)
	offline(t, b)
	ready = shipped(t, b, strings.Replace(only("none"), "require(", fmt.Sprintf(`off[#off + 1] = { "file://%[1]s/one.wraith" }
off[#off + 1] = { "file://%[1]s/two.wraith" }
require(`, t.TempDir()), 1))
	runWorkspace(t, b, ready, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		return settled(ctx, loop, func() bool { return strings.Contains(b.notice, "2 packages could not be fetched") })
	})
	if left := privateFiles(t, b); len(left) != 0 {
		t.Fatalf("left %v", left)
	}
}

// TestThePageSaysWhatIsBeingInstalled while a start fetches, and calls nothing failed that is still to come.
func TestThePageSaysWhatIsBeingInstalled(t *testing.T) {
	slowGit(t)
	a := fixture(t)
	offline(t, a)
	a.Update(tea.WindowSizeMsg{Width: 140, Height: 44})
	source := strings.Replace(only("none"), "require(", fmt.Sprintf(`off[#off + 1] = { "file://%s" }
off[#off + 1] = { "file://%s/gone.wraith" }
require(`, colorsRepository(t, "slow.wraith", map[string]string{"slow": "#112233"}), t.TempDir()), 1)
	ready := shipped(t, a, source)
	var pages []string
	page := func(rows ...string) func() bool {
		return func() bool {
			view := ansi.Strip(a.View())
			pages = append(pages, view)
			return !slices.ContainsFunc(rows, func(row string) bool { return !regexp.MustCompile(row).MatchString(view) })
		}
	}
	runWorkspace(t, a, ready, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		loop(func() tea.Cmd { return a.runCommand("/shroud") })
		if err := settled(ctx, loop, page(`slow\.wraith +installing `, `gone\.wraith +installing `)); err != nil {
			return fmt.Errorf("%w:\n%s", err, pages[len(pages)-1])
		}
		for _, page := range pages {
			if strings.Contains(page, "failed") {
				return fmt.Errorf("failed before it was:\n%s", page)
			}
		}
		if err := settled(ctx, loop, page(`slow\.wraith +installed · `, `gone\.wraith +missing · failed`)); err != nil {
			return fmt.Errorf("%w:\n%s", err, pages[len(pages)-1])
		}
		return nil
	})
}

// TestAPackageWithTooManyThemesHoldsNothingBack and says so itself.
func TestAPackageWithTooManyThemesHoldsNothingBack(t *testing.T) {
	a := fixture(t)
	offline(t, a)
	a.Update(tea.WindowSizeMsg{Width: 140, Height: 44})
	many := filepath.Join(t.TempDir(), "many.wraith")
	if err := os.MkdirAll(filepath.Join(many, "colors"), 0o700); err != nil {
		t.Fatal(err)
	}
	for index := range 1025 {
		if err := os.WriteFile(filepath.Join(many, "colors", fmt.Sprintf("many%d.lua", index)), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	dusk := colorsRepository(t, "dusk.wraith", map[string]string{"dusk": "#112233"})
	ready := shipped(t, a, strings.Replace(only("themes"), "require(", fmt.Sprintf(`off[#off + 1] = { dir = %q }
off[#off + 1] = { dir = %q }
require(`, many, dusk), 1))
	var page string
	runWorkspace(t, a, ready, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := settled(ctx, loop, func() bool { return strings.Contains(a.notice, "the themes of many.wraith are left out: ") }); err != nil {
			return fmt.Errorf("%w: %s", err, a.notice)
		}
		if err := settled(ctx, loop, func() bool { return slices.Contains(offeredThemes(a), "dusk") }); err != nil {
			return err
		}
		loop(func() tea.Cmd { return a.runCommand("/shroud") })
		return settled(ctx, loop, func() bool {
			page = ansi.Strip(a.View())
			return strings.Contains(page, "dusk.wraith")
		})
	})
	if names := a.themeNames(); slices.ContainsFunc(names, func(name string) bool { return strings.HasPrefix(name, "many") }) {
		t.Fatalf("%d themes", len(names))
	}
	if !regexp.MustCompile(`many\.wraith .*failed`).MatchString(page) || strings.Count(page, "failed") != 1 {
		t.Fatal(page)
	}
}
