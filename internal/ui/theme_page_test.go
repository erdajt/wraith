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
	"github.com/erdajt/wraith/internal/plugin"
)

// TestTheThemePageFetchesUsesAndDropsATheme shows none first, fetches what is chosen, keeps the choice, draws a sample of
// it and takes the terminal's colors again.
func TestTheThemePageFetchesUsesAndDropsATheme(t *testing.T) {
	a := fixture(t)
	offline(t, a)
	a.Update(tea.WindowSizeMsg{Width: 140, Height: 44})
	a.Config.Theme, a.Config.Themes = "", nil
	ready := shipped(t, a, fmt.Sprintf(`package.preload["wraith.themes.known"] = function()
	return {
		{ title = "dusk and dawn", repository = "file://%s", names = { "dusk" } },
	}
end
`, duskRepository(t))+only("themes"))
	shown := func(text string) func() bool {
		return func() bool { return strings.Contains(ansi.Strip(a.View()), text) }
	}
	var before, after, sample string
	var kept config.Config
	runWorkspace(t, a, ready, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := settled(ctx, loop, func() bool { _, there := a.pluginManifest.LookupCommand("theme"); return there }); err != nil {
			return err
		}
		loop(func() tea.Cmd { return a.runCommand("/theme") })
		if err := settled(ctx, loop, shown("dusk and dawn · enter installs file://")); err != nil {
			return err
		}
		loop(func() tea.Cmd {
			before = ansi.Strip(a.View())
			a.feedInput("jjj")
			return a.key(tea.KeyMsg{Type: tea.KeyEnter})
		})
		if err := settled(ctx, loop, func() bool { return a.Config.Theme == "dusk" && a.Config.Palette().Accent == "#112233" }); err != nil {
			return fmt.Errorf("%w: %s", err, a.notice)
		}
		kept, _ = config.LoadDirectory(a.Paths.Config)

		if err := settled(ctx, loop, themeFetched(a)); err != nil {
			return err
		}
		loop(func() tea.Cmd { return a.runCommand("/theme") })
		if err := settled(ctx, loop, shown("● dusk")); err != nil {
			return err
		}
		loop(func() tea.Cmd {
			after, sample = ansi.Strip(a.View()), a.View()
			return a.runCommand("/theme none")
		})
		return settled(ctx, loop, func() bool { return a.Config.Theme == "" && shown("● none")() })
	})

	if !strings.Contains(before, "● none") || !strings.Contains(before, "○ dusk") {
		t.Fatalf("the page does not start with the terminal's colors:\n%s", before)
	}
	if kept.Theme != "dusk" || len(kept.Themes) != 0 || fmt.Sprint(kept.Packages["shroud"]["first"]) == "[]" {
		t.Fatalf("config.yaml keeps %q, %v and %v", kept.Theme, kept.Themes, kept.Packages)
	}
	if strings.Contains(after, "enter installs") || !strings.Contains(after, " text ") || !strings.Contains(sample, color("#445566", false)) {
		t.Fatalf("the theme that was fetched has no sample:\n%s", after)
	}
}

// TestAThemeThatCannotBeFetchedHoldsNothingBack installs the other package beside it, says plainly that a package lacks
// a theme, and tries again when the one that failed is chosen once more.
func TestAThemeThatCannotBeFetchedHoldsNothingBack(t *testing.T) {
	a := fixture(t)
	offline(t, a)
	dusk, gone := "file://"+duskRepository(t), "file://"+t.TempDir()+"/gone.wraith"
	chosen, err := config.LoadDirectory(a.Paths.Config)
	if err != nil {
		t.Fatal(err)
	}
	chosen.Theme, chosen.Packages = "gone", map[string]map[string]any{"shroud": {"first": []any{gone, dusk}}}
	if err := config.Save(config.File(a.Paths.Config), chosen); err != nil {
		t.Fatal(err)
	}
	a.Config = chosen
	ready := shipped(t, a, fmt.Sprintf(`package.preload["wraith.themes.known"] = function()
	return {
		{ title = "dusk and dawn", repository = "%s", names = { "dusk", "dawn" } },
		{ title = "nowhere", repository = "%s", names = { "gone" } },
	}
end
`, dusk, gone)+only("themes"))
	told := func(text string) func() bool { return func() bool { return strings.Contains(a.notice, text) } }
	runWorkspace(t, a, ready, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := settled(ctx, loop, themeFetched(a)); err != nil {
			return fmt.Errorf("the other package waits: %w: %s", err, a.notice)
		}
		if err := settled(ctx, loop, told("no theme is called gone")); err != nil {
			return fmt.Errorf("nobody says that the theme is missing: %w: %s", err, a.notice)
		}
		loop(func() tea.Cmd { return a.runCommand("/theme dawn") })
		if err := settled(ctx, loop, told("dusk.wraith has no theme dawn")); err != nil {
			return fmt.Errorf("a theme the package lacks: %w: %s", err, a.notice)
		}
		loop(func() tea.Cmd { return a.runCommand("/theme gone") })
		if err := settled(ctx, loop, told("/shroud remove gone.wraith")); err != nil {
			return fmt.Errorf("a theme that cannot be fetched: %w: %s", err, a.notice)
		}
		return nil
	})
}

// themeFetched reports whether /theme offers a theme that is there already.
func themeFetched(a *App) func() bool {
	return func() bool {
		command, _ := a.pluginManifest.LookupCommand("theme")
		return slices.ContainsFunc(command.Choices, func(choice plugin.CommandChoice) bool { return choice.Detail == "use it" })
	}
}
