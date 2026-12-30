package ui

import (
	"context"
	"regexp"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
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
