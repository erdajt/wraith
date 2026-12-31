package ui

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/config"
)

// TestTheThemePageShowsUsesAndDropsATheme draws the theme that was chosen before with the first frame, lists the themes
// of each package below its name, and one of the user's own in place of a package's under yours.
func TestTheThemePageShowsUsesAndDropsATheme(t *testing.T) {
	a := fixture(t)
	offline(t, a)
	a.Update(tea.WindowSizeMsg{Width: 140, Height: 44})
	a.Config.Theme, a.Config.Themes = "dusk-moon", nil
	polar := colorsRepository(t, "polar.wraith", map[string]string{"nord": "#998877", "torn": "nonsense"})
	dusk := colorsRepository(t, "dusk.wraith", map[string]string{"dusk": "#223344", "dusk-moon": "#232136"})
	ready := shipped(t, a, strings.Replace(only("themes"), "require(", fmt.Sprintf(`off[#off + 1] = { dir = %q }
off[#off + 1] = { dir = %q }
require(`, dusk, polar), 1)+`
wraith.theme.register("nord", { bg = "#000000", fg = "#ffffff", muted = "#888888", accent = "#112233", second = "#445566", border = "#333333", warn = "#ffaa00" })
`)
	if first := a.palette().Accent; first != "#232136" {
		t.Fatalf("the first frame is not drawn in the chosen theme: %q", first)
	}
	shown := func(text string) func() bool {
		return func() bool { return strings.Contains(ansi.Strip(a.View()), text) }
	}
	var page, sample string
	var kept config.Config
	runWorkspace(t, a, ready, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := settled(ctx, loop, func() bool { return len(offeredThemes(a)) == 5 }); err != nil {
			return fmt.Errorf("%w: %v", err, offeredThemes(a))
		}
		loop(func() tea.Cmd { return a.runCommand("/theme") })
		if err := settled(ctx, loop, shown("● dusk-moon")); err != nil {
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
		if err := settled(ctx, loop, func() bool { return a.Config.Theme == "nord" && a.palette().Accent == "#112233" }); err != nil {
			return fmt.Errorf("%w: %s", err, a.notice)
		}
		loop(func() tea.Cmd { return a.runCommand("/theme torn") })
		if err := settled(ctx, loop, func() bool { return strings.Contains(a.notice, "torn.lua") }); err != nil {
			return fmt.Errorf("%w: %s", err, a.notice)
		}
		loop(func() tea.Cmd {
			kept, _ = config.LoadDirectory(a.Paths.Config)
			return a.runCommand("/theme none")
		})
		return settled(ctx, loop, func() bool { return a.Config.Theme == "" && shown("● none")() })
	})

	var names []string
	for _, line := range strings.Split(page, "\n") {
		if fields := regexp.MustCompile(`(○|●) (\S+)|(yours|dusk|polar) *│`).FindStringSubmatch(line); fields != nil {
			names = append(names, fields[2]+fields[3])
		}
	}
	if got := strings.Join(names, " "); got != "none yours nord dusk dusk dusk-moon polar torn" || !regexp.MustCompile(`torn +cannot be read`).MatchString(page) {
		t.Fatalf("the page has %s:\n%s", got, page)
	}
	if !strings.Contains(sample, color("#445566", false)) {
		t.Fatalf("a theme has no sample:\n%s", page)
	}
	if kept.Theme != "nord" || len(kept.Themes) != 0 {
		t.Fatalf("config.yaml keeps %q and %v", kept.Theme, kept.Themes)
	}
}

// TestTheThemePageSaysWhatToAdd while there are no themes, and lists them as soon as there are.
func TestTheThemePageSaysWhatToAdd(t *testing.T) {
	a := fixture(t)
	offline(t, a)
	a.Update(tea.WindowSizeMsg{Width: 140, Height: 44})
	a.Config.Theme, a.Config.Themes = "", nil
	ready := shipped(t, a, only("themes")+fmt.Sprintf(`wraith.commands.create("come", function() wraith.theme.path(%q, { from = "dusk" }) end)`,
		colorsFolder(t, t.TempDir(), map[string]string{"dusk": "#112233"})))
	shown := func(text string) func() bool {
		return func() bool { return strings.Contains(ansi.Strip(a.View()), text) }
	}
	runWorkspace(t, a, ready, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := settled(ctx, loop, func() bool { return len(offeredThemes(a)) == 1 }); err != nil {
			return err
		}
		loop(func() tea.Cmd { return a.runCommand("/theme") })
		if err := settled(ctx, loop, shown(`{ "erdajt/rose-pine.wraith" }`)); err != nil {
			return fmt.Errorf("%w: %s", err, a.notice)
		}
		loop(func() tea.Cmd { return a.runCommand("come") })
		return settled(ctx, loop, func() bool { return shown("○ dusk")() && !shown("rose-pine")() && len(offeredThemes(a)) == 2 })
	})
}

// TestAThemeSomebodySharesIsInstalledFromInitLua as a file and as one an older package registers. the package beside
// them, which cannot be fetched, holds nothing back.
func TestAThemeSomebodySharesIsInstalledFromInitLua(t *testing.T) {
	for theme, declared := range map[string]string{
		"dusk": fmt.Sprintf(`{ "file://%s", config = true, priority = 1000 }`, duskRepository(t)),
		"dawn": fmt.Sprintf(`{ "file://%s" }`, colorsRepository(t, "dawn.wraith", map[string]string{"dawn": "#112233"})),
	} {
		a := fixture(t)
		offline(t, a)
		a.Config.Theme = theme
		ready := shipped(t, a, strings.Replace(only("themes"), "require(", fmt.Sprintf(`off[#off + 1] = %s
off[#off + 1] = { "file://%s/gone.wraith", config = true }
require(`, declared, t.TempDir()), 1))
		runWorkspace(t, a, ready, func(ctx context.Context, loop func(func() tea.Cmd)) error {
			if err := settled(ctx, loop, func() bool {
				return a.palette().Accent == "#112233" && slices.Contains(offeredThemes(a), theme)
			}); err != nil {
				return fmt.Errorf("%w: %s", err, a.notice)
			}
			return nil
		})
	}
}

// offeredThemes are the names /theme completes, none first, then those of the user, then those of packages.
func offeredThemes(a *App) []string {
	command, _ := a.pluginManifest.LookupCommand("theme")
	var names []string
	for _, choice := range command.Choices {
		names = append(names, choice.Text)
	}
	return names
}
