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
		if err := settled(ctx, loop, func() bool { return offered(a, "send_message") && len(a.pluginManifest.Listeners["jobs_changed"]) > 0 }); err != nil {
			return err
		}
		loop(func() tea.Cmd { return a.runCommand("/Shroud") })
		if err := settled(ctx, loop, func() bool { return floating() != nil && shown("agents.wraith")() && shown("tasks.wraith")() }); err != nil {
			return err
		}
		loop(func() tea.Cmd {
			placed, alone = floating().window, len(a.surfaceWindows)
			a.feedInput("G")
			return a.key(tea.KeyMsg{Type: tea.KeyEnter})
		})
		if err := settled(ctx, loop, shown("source: https://github.com/erdajt/tasks.wraith.git")); err != nil {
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
	if !regexp.MustCompile(`● agents\.wraith +loaded · shipped`).MatchString(screen) || !regexp.MustCompile(`● statusline\.wraith +loaded · shipped`).MatchString(screen) || !regexp.MustCompile(`● tasks\.wraith +loaded · shipped`).MatchString(screen) || !strings.Contains(screen, "shipped with wraith") {
		t.Fatalf("the shipped package does not read as shipped:\n%s", screen)
	}
}
