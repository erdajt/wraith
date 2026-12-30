package ui

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/distribution"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/runner"
)

// shippedRoot is a distributed package as a test loads it by hand, or the checkout an environment variable names.
func shippedRoot(t *testing.T, name, variable string, namespaces ...string) plugin.PackageRoot {
	t.Helper()
	directory := os.Getenv(variable)
	if directory == "" {
		selected, err := distribution.Prepare(t.Context(), name, t.TempDir(), 2)
		if err != nil {
			t.Fatal(err)
		}
		directory = selected.Path
	}
	return plugin.PackageRoot{Directory: directory, Namespaces: namespaces}
}

// TestExtensionPagesNameTheirKeysAsTheirOptionSays draws each shipped page with the user's tips off: the keys are
// named by default, left out when the page is told so, and left out when it is told to follow the tips. escape closes it.
func TestExtensionPagesNameTheirKeysAsTheirOptionSays(t *testing.T) {
	pages := []struct{ name, command, marker, source string }{
		{"agents", "agents", "enter open", `wraith.plugins.load("wraith.agents", { page = OPTIONS }, { name = "agents" })`},
		{"jobs", "jobs", "enter output", `wraith.plugins.load("wraith.tasks", { tools = false, strip = false, page = OPTIONS }, { name = "tasks" })`},
		{"list", "todo", "dd delete", `wraith.plugins.load("wraith.tasks", { tools = false, strip = false, list = OPTIONS }, { name = "tasks" })`},
		{"variables", "env", "enter what is said of it", `wraith.plugins.load("veil", OPTIONS, { name = "veil" })`},
		{"skills", "skills", "q close", `wraith.plugins.load("grimoire", OPTIONS, { name = "grimoire" })`},
		{"shroud", "packages", "S sync", strings.Replace(managerViewFixture, `{keys={refresh="R"}}`, "OPTIONS", 1)},
	}
	roots := map[string]plugin.PackageRoot{
		"agents":    agentsRoot(t),
		"jobs":      shippedRoot(t, "tasks", "WRAITH_TASKS_SOURCE", "wraith.tasks"),
		"list":      shippedRoot(t, "tasks", "WRAITH_TASKS_SOURCE", "wraith.tasks"),
		"variables": shippedRoot(t, "veil", "WRAITH_VEIL_SOURCE", "veil"),
		"skills":    shippedRoot(t, "grimoire", "WRAITH_GRIMOIRE_SOURCE", "grimoire"),
		"shroud":    shippedRoot(t, "shroud", "WRAITH_SHROUD_SOURCE", "shroud", "wraith.manager"),
	}
	for _, page := range pages {
		for options, named := range map[string]bool{`{}`: true, `{ hints = false }`: false, `{ hints = "tips" }`: false} {
			t.Run(page.name+" "+options, func(t *testing.T) {
				a := pluginFixture(t, "wraith.config.setup({ tips = false })\n"+strings.Replace(page.source, "OPTIONS", options, 1), roots[page.name])
				a.width, a.height = 120, 40
				if a.Config.Tips {
					t.Fatal("the tips are on")
				}
				text := ""
				runWorkspace(t, a, a.runCommand(page.command), func(ctx context.Context, loop func(func() tea.Cmd)) error {
					if err := settled(ctx, loop, func() bool {
						if reader := a.inputReader(); reader != nil {
							text = strings.TrimSpace(reader.Buffer.String())
						}
						return text != ""
					}); err != nil {
						return err
					}
					loop(func() tea.Cmd { return a.key(tea.KeyMsg{Type: tea.KeyEsc}) })
					return settled(ctx, loop, func() bool { return len(a.plugins.Surfaces().Index().Windows) == 0 })
				})
				if strings.Contains(text, page.marker) != named {
					t.Fatalf("keys named %v, wanted %v:\n%s", !named, named, text)
				}
			})
		}
	}
}

// TestShippedPagesOpenByTheirDefaultKeys opens and closes the page of agents and opens the page of jobs by the keys
// they come with.
func TestShippedPagesOpenByTheirDefaultKeys(t *testing.T) {
	a := fixture(t)
	a.width, a.height, a.focus = 120, 40, "chat"
	ready := shipped(t, a, "")
	requests(a)
	alt := func(r rune) tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}, Alt: true} }
	pages := func() int { return len(a.plugins.Surfaces().Index().Windows) }
	var agents, closed, id, jobs string
	step := "start"
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("stopped at: %s · %q · %d pages · mode %s", step, a.notice, pages(), a.inputMode())
		}
	})
	runWorkspace(t, a, ready, func(ctx context.Context, loop func(func() tea.Cmd)) (err error) {
		step = "the packages load"
		if err = settled(ctx, loop, func() bool {
			return slices.ContainsFunc(a.pluginManifest.Commands, func(c plugin.Command) bool { return c.Name == "jobs" })
		}); err != nil {
			return err
		}
		step = "alt+a opens"
		loop(func() tea.Cmd { return a.key(alt('a')) })
		if err = settled(ctx, loop, func() bool { return pages() == 1 && a.inputReader() != nil }); err != nil {
			return fmt.Errorf("alt+a did not open the page of agents: %w", err)
		}
		step = "alt+a closes"
		loop(func() tea.Cmd {
			agents = a.inputReader().Buffer.String()
			return a.key(alt('a'))
		})
		if err = settled(ctx, loop, func() bool { return pages() == 0 }); err != nil {
			return fmt.Errorf("alt+a did not close the page of agents: %w", err)
		}
		step = "alt+j opens"
		loop(func() tea.Cmd {
			closed = a.notice
			id = launched(t, a, runner.Record{Session: a.Session.ID, Command: "printf first; sleep 30", Title: "scan the lab"})
			return a.key(alt('j'))
		})
		if err = settled(ctx, loop, func() bool {
			return pages() == 1 && a.inputReader() != nil && strings.Contains(a.inputReader().Buffer.String(), "scan the lab")
		}); err != nil {
			return fmt.Errorf("alt+j did not open the page of jobs: %w", err)
		}
		loop(func() tea.Cmd {
			jobs = a.inputReader().Buffer.String()
			a.cancelJob(id)
			return nil
		})
		return nil
	})
	if !strings.Contains(agents, "your conversation") || !strings.HasPrefix(jobs, "○ scan the lab") {
		t.Fatalf("the default keys did not lead to the pages: %q\nagents:\n%s\njobs:\n%s", closed, agents, jobs)
	}
}

// TestShippedTasksDrawWhereTheyAreTold puts the running strip in a column beside the conversation and in the last
// row, which it takes from the status line while something runs and gives back after.
func TestShippedTasksDrawWhereTheyAreTold(t *testing.T) {
	for position, slot := range map[string]string{"sidebar": "sidebar", "footer": "footer"} {
		t.Run(position, func(t *testing.T) {
			a := fixture(t)
			a.width, a.height, a.focus = 120, 40, "chat"
			ready := shipped(t, a, `require("shroud").setup({ { "erdajt/tasks.wraith", opts = { strip = { position = "`+position+`", background = "rows" } } } })`)
			requests(a)
			drawn := func() string {
				region, _ := a.surfaceRegion(slot)
				return strings.Join(region.Lines, "\n")
			}
			var during, after string
			var narrowed bool
			runWorkspace(t, a, ready, func(ctx context.Context, loop func(func() tea.Cmd)) (err error) {
				var id string
				loop(func() tea.Cmd {
					id = launched(t, a, runner.Record{Session: a.Session.ID, Command: "sleep 30", Title: "scan the lab"})
					return nil
				})
				if err = settled(ctx, loop, func() bool { return strings.Contains(drawn(), "scan the lab") }); err != nil {
					return err
				}
				loop(func() tea.Cmd {
					during, narrowed = drawn(), a.conversationWidth() < a.mainWidth()
					a.cancelJob(id)
					return nil
				})
				if err = settled(ctx, loop, func() bool { return !strings.Contains(drawn(), "scan the lab") }); err != nil {
					return err
				}
				loop(func() tea.Cmd {
					after = drawn()
					return nil
				})
				return nil
			})
			if a.geometry().activityRows != 0 || !strings.Contains(during, "scan the lab") || narrowed != (position == "sidebar") {
				t.Fatalf("the strip is not drawn in the %s: %q, narrowed %v", position, during, narrowed)
			}
			if position == "sidebar" && after != "" || position == "footer" && !strings.Contains(after, "test-model") {
				t.Fatalf("the %s was not given back: %q", position, after)
			}
		})
	}
}
