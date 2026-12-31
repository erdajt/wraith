package ui

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/config"
	"github.com/erdajt/wraith/internal/plugin"
)

// TestShroudManagesPackagesInOneCenteredWindow opens the shipped manager and acts in it without a further dialog.
func TestShroudManagesPackagesInOneCenteredWindow(t *testing.T) {
	a := fixture(t)
	a.Update(tea.WindowSizeMsg{Width: 140, Height: 44})
	ready := shipped(t, a, "")
	floating := func() *surfaceView {
		for _, view := range a.windows {
			if view.surface != nil && view.surface.window.Kind == "float" {
				return view.surface
			}
		}
		return nil
	}
	shown := func(text string) func() bool {
		return func() bool { return strings.Contains(ansi.Strip(a.View()), text) }
	}
	var placed plugin.SurfaceWindow
	var alone int
	var unfolded string
	runWorkspace(t, a, ready, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := settled(ctx, loop, func() bool { return offered(a, "send_message") && offered(a, "task_output") }); err != nil {
			return err
		}
		loop(func() tea.Cmd { return a.runCommand("/Shroud") })
		if err := settled(ctx, loop, func() bool { return floating() != nil && shown("agents.wraith")() && shown("veil.wraith")() }); err != nil {
			return err
		}
		loop(func() tea.Cmd {
			placed, alone = floating().window, len(a.surfaceWindows)
			a.feedInput("G")
			return a.key(tea.KeyMsg{Type: tea.KeyEnter})
		})
		if err := settled(ctx, loop, shown("source: https://github.com/erdajt/veil.wraith.git")); err != nil {
			return err
		}
		loop(func() tea.Cmd {
			unfolded = ansi.Strip(a.View())
			return a.key(key("q"))
		})
		return settled(ctx, loop, func() bool { return floating() == nil })
	})

	if placed.Position != "center" || placed.Title != "shroud" || alone != 1 {
		t.Fatalf("the manager did not open as one centered window: %+v among %d", placed, alone)
	}
	screen := unfolded
	if a.popup != nil || a.pluginDialog != nil || len(a.surfaceWindows) != 0 || !strings.Contains(screen, "S sync") {
		t.Fatalf("managing a package opened something besides its window:\n%s", screen)
	}
	if !regexp.MustCompile(`● agents\.wraith +loaded · shipped`).MatchString(screen) || !regexp.MustCompile(`● approval\.wraith +loaded · shipped`).MatchString(screen) || !regexp.MustCompile(`● statusline\.wraith +loaded · shipped`).MatchString(screen) || !regexp.MustCompile(`● tasks\.wraith +loaded · shipped`).MatchString(screen) || !regexp.MustCompile(`● veil\.wraith +loaded · shipped`).MatchString(screen) || !strings.Contains(screen, "shipped with wraith") {
		t.Fatalf("the shipped package does not read as shipped:\n%s", screen)
	}
}

// TestShroudFiltersAndProfilesInItsWindow narrows the rows to the words given and lists what loaded by its time.
func TestShroudFiltersAndProfilesInItsWindow(t *testing.T) {
	a := fixture(t)
	a.Update(tea.WindowSizeMsg{Width: 140, Height: 44})
	ready := shipped(t, a, "")
	shown := func(text string) func() bool {
		return func() bool { return strings.Contains(ansi.Strip(a.View()), text) }
	}
	var filtered, asked, profiled string
	runWorkspace(t, a, ready, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := settled(ctx, loop, func() bool { return offered(a, "send_message") && offered(a, "task_output") }); err != nil {
			return err
		}
		loop(func() tea.Cmd { return a.runCommand("/shroud filter tasks") })
		if err := settled(ctx, loop, shown("matching tasks: 1 of ")); err != nil {
			return err
		}
		loop(func() tea.Cmd {
			filtered = ansi.Strip(a.View())
			return a.key(key("f"))
		})
		if err := settled(ctx, loop, shown("show packages matching")); err != nil {
			return err
		}
		loop(func() tea.Cmd {
			asked = ansi.Strip(a.View())
			return a.key(tea.KeyMsg{Type: tea.KeyEsc})
		})
		loop(func() tea.Cmd { return a.key(tea.KeyMsg{Type: tea.KeyEsc}) })
		if err := settled(ctx, loop, func() bool { return a.pluginDialog == nil }); err != nil {
			return err
		}
		loop(func() tea.Cmd { return a.runCommand("/shroud profile") })
		if err := settled(ctx, loop, shown("slowest first")); err != nil {
			return err
		}
		loop(func() tea.Cmd {
			profiled = ansi.Strip(a.View())
			return nil
		})
		return nil
	})

	if !strings.Contains(filtered, "tasks.wraith") || strings.Contains(filtered, "agents.wraith") || !strings.Contains(filtered, "f filter") {
		t.Fatalf("the filter did not narrow the rows:\n%s", filtered)
	}
	if !strings.Contains(asked, "tasks") {
		t.Fatalf("the filter key did not ask with the words in force:\n%s", asked)
	}
	if !regexp.MustCompile(`\d+ loaded in \d+\.\d ms · slowest first`).MatchString(profiled) || !regexp.MustCompile(`● agents\.wraith +\d+\.\d ms +with what it pulled in \d+\.\d ms +loaded #\d`).MatchString(profiled) {
		t.Fatalf("the profile does not list the loaded packages by their time:\n%s", profiled)
	}
}

// TestShroudAddsAPackageFromInsideWraith keeps a repository in config.yaml, installs and loads it without a restart,
// starts it with the next one and takes it away again.
func TestShroudAddsAPackageFromInsideWraith(t *testing.T) {
	remote := duskRepository(t)
	a := fixture(t)
	offline(t, a)
	a.Update(tea.WindowSizeMsg{Width: 140, Height: 44})
	ready := shipped(t, a, only("none"))
	known := func() bool { return a.Config.Themes["dusk"].Accent == "#112233" }
	kept := func() config.Config {
		c, err := config.LoadDirectory(a.Paths.Config)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	runWorkspace(t, a, ready, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		loop(func() tea.Cmd { return a.runCommand("/shroud add file://" + remote) })
		if err := settled(ctx, loop, known); err != nil {
			return fmt.Errorf("the package is not loaded: %w: %s", err, a.notice)
		}
		return nil
	})
	if got := kept().Packages["shroud"]["added"]; !reflect.DeepEqual(got, []any{"file://" + remote}) {
		t.Fatalf("config.yaml keeps %v", got)
	}

	paths, chosen := a.Paths, kept()
	a = fixture(t)
	a.Paths, a.Config = paths, chosen
	next := shipped(t, a, only("none"))
	runWorkspace(t, a, next, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := settled(ctx, loop, known); err != nil {
			return err
		}
		loop(func() tea.Cmd { return a.runCommand("/shroud remove dusk.wraith") })
		return settled(ctx, loop, func() bool { return !known() })
	})
	if got := kept().Packages["shroud"]["added"]; !reflect.DeepEqual(got, []any{}) {
		t.Fatalf("config.yaml still keeps %v", got)
	}
}

// only is an init.lua that turns every shipped package off but the one named, which starts in less time.
func only(name string) string {
	return fmt.Sprintf(`local off = {}
for _, entry in ipairs(wraith.plugins.official()) do
	if entry.name ~= %q then
		off[#off + 1] = { "erdajt/" .. entry.name .. ".wraith", enabled = false }
	end
end
require("shroud").setup(off)
`, name)
}

// duskRepository is a git repository of a package that brings the theme dusk.
func duskRepository(t *testing.T) string {
	t.Helper()
	remote := filepath.Join(t.TempDir(), "dusk.wraith")
	if err := os.MkdirAll(filepath.Join(remote, "lua", "dusk"), 0o700); err != nil {
		t.Fatal(err)
	}
	source := "return { setup = function()\n\twraith.theme.register(\"dusk\", " +
		`{ bg = "#000000", fg = "#ffffff", muted = "#888888", accent = "#112233", second = "#445566", border = "#333333", warn = "#ffaa00" })` + "\nend }\n"
	if err := os.WriteFile(filepath.Join(remote, "lua", "dusk", "init.lua"), []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, arguments := range [][]string{{"init", "-q", "-b", "main"}, {"add", "."}, {"-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-qm", "dusk"}} {
		if out, err := exec.Command("git", append([]string{"-C", remote}, arguments...)...).CombinedOutput(); err != nil {
			t.Fatalf("git: %v\n%s", err, out)
		}
	}
	return remote
}

// offline keeps an application that reads its configuration again away from every model server.
func offline(t *testing.T, a *App) {
	t.Helper()
	settings := "version: 6\nauto_start: false\nhost: http://127.0.0.1:1\nmodel: test-model\n"
	if err := os.WriteFile(config.File(a.Paths.Config), []byte(settings), 0o600); err != nil {
		t.Fatal(err)
	}
}
