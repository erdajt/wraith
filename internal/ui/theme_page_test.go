package ui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/config"
)

// TestTheThemePageShowsUsesAndDropsATheme draws the theme that was chosen before with the first frame, lists the shipped
// ones, and puts one of the user's own with a name of theirs under yours.
func TestTheThemePageShowsUsesAndDropsATheme(t *testing.T) {
	a := fixture(t)
	offline(t, a)
	a.Update(tea.WindowSizeMsg{Width: 140, Height: 44})
	a.Config.Theme, a.Config.Themes = "rose-pine-moon", nil
	ready := shipped(t, a, only("themes")+`
wraith.theme.register("nord", { bg = "#000000", fg = "#ffffff", muted = "#888888", accent = "#112233", second = "#445566", border = "#333333", warn = "#ffaa00" })
`)
	if first := a.Config.Palette().BG; first != "#232136" {
		t.Fatalf("the first frame is not drawn in the chosen theme: %q", first)
	}
	shown := func(text string) func() bool {
		return func() bool { return strings.Contains(ansi.Strip(a.View()), text) }
	}
	var page, sample string
	var kept config.Config
	runWorkspace(t, a, ready, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := settled(ctx, loop, func() bool { return offeredThemes(a)[1] == "nord" }); err != nil {
			return fmt.Errorf("%w: %v", err, offeredThemes(a))
		}
		loop(func() tea.Cmd { return a.runCommand("/theme") })
		if err := settled(ctx, loop, shown("● rose-pine-moon")); err != nil {
			return fmt.Errorf("%w: %s", err, a.notice)
		}
		loop(func() tea.Cmd {
			a.feedInput("gg")
			page, sample = ansi.Strip(a.View()), a.View()
			return nil
		})
		loop(func() tea.Cmd {
			a.feedInput("jjj")
			return a.key(tea.KeyMsg{Type: tea.KeyEnter})
		})
		if err := settled(ctx, loop, func() bool { return a.Config.Theme == "nord" && a.Config.Palette().Accent == "#112233" }); err != nil {
			return fmt.Errorf("%w: %s", err, a.notice)
		}
		loop(func() tea.Cmd {
			kept, _ = config.LoadDirectory(a.Paths.Config)
			return a.runCommand("/theme none")
		})
		return settled(ctx, loop, func() bool { return a.Config.Theme == "" && shown("● none")() })
	})

	yours, others, _ := strings.Cut(page, "rosé pine")
	if !strings.Contains(yours, "yours") || !strings.Contains(yours, "○ nord") || strings.Contains(others, "○ nord ") || !strings.Contains(others, "tokyonight-night") {
		t.Fatalf("the page does not tell the user's themes from the shipped ones:\n%s", page)
	}
	if !strings.Contains(sample, color("#445566", false)) {
		t.Fatalf("a theme has no sample:\n%s", page)
	}
	if kept.Theme != "nord" || len(kept.Themes) != 0 {
		t.Fatalf("config.yaml keeps %q and %v", kept.Theme, kept.Themes)
	}
}

// TestAThemeSomebodySharesIsInstalledFromInitLua and the package beside it, which cannot be fetched, holds nothing back.
func TestAThemeSomebodySharesIsInstalledFromInitLua(t *testing.T) {
	a := fixture(t)
	offline(t, a)
	a.Config.Theme = "dusk"
	declared := fmt.Sprintf(`off[#off + 1] = { "file://%s", config = true, priority = 1000 }
off[#off + 1] = { "file://%s/gone.wraith", config = true }
`, duskRepository(t), t.TempDir())
	setup := `require("shroud").setup(off)`
	ready := shipped(t, a, strings.Replace(only("themes"), setup, declared+setup, 1))
	runWorkspace(t, a, ready, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := settled(ctx, loop, func() bool {
			return a.Config.Palette().Accent == "#112233" && slices.Contains(offeredThemes(a), "dusk")
		}); err != nil {
			return fmt.Errorf("%w: %s", err, a.notice)
		}
		return nil
	})
}

// offeredThemes are the names /theme completes, none first and then those of the user.
func offeredThemes(a *App) []string {
	command, _ := a.pluginManifest.LookupCommand("theme")
	var names []string
	for _, choice := range command.Choices {
		names = append(names, choice.Text)
	}
	return names
}
