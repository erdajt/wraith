package ui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/plugin"
)

// shipped loads the release's pinned packages over a configuration and returns the startup event to deliver.
// without one the init.lua that is there stays, or an empty one keeps the first configuration away.
// the model's context is made large: every shipped tool is described to it, and no step should wait to compact.
func shipped(t *testing.T, a *App, configuration string) tea.Cmd {
	t.Helper()
	path := filepath.Join(a.Paths.Config, "init.lua")
	if _, err := os.Stat(path); err != nil || configuration != "" {
		if err := os.WriteFile(path, []byte(configuration), 0600); err != nil {
			t.Fatal(err)
		}
	}
	r, err := LoadPlugin(t.Context(), a.Paths.Config, a.Config, a.Paths)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Close)
	a.plugins, a.pluginManifest = r, r.Manifest()
	a.Config = a.pluginManifest.Config
	a.actions = a.pluginActions(a.pluginManifest)
	a.withhold(a.pluginManifest.Unready)
	a.Config = a.Config.WithModelContext(a.Session.Model, 1<<17)
	return a.announceReady()
}

// settled waits on the application loop until done reports true.
func settled(ctx context.Context, loop func(func() tea.Cmd), done func() bool) error {
	polling := time.NewTicker(5 * time.Millisecond)
	defer polling.Stop()
	for {
		result := make(chan bool, 1)
		loop(func() tea.Cmd {
			result <- done()
			return nil
		})
		select {
		case ok := <-result:
			if ok {
				return nil
			}
		case <-ctx.Done():
			return ctx.Err()
		}
		select {
		case <-polling.C:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func TestSettledCancellationAllowsLateCallback(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var callback func() tea.Cmd
	err := settled(ctx, func(step func() tea.Cmd) { callback = step; cancel() }, func() bool { return false })
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled wait: %v", err)
	}
	finished := make(chan struct{})
	go func() { callback(); close(finished) }()
	select {
	case <-finished:
	case <-time.After(time.Second):
		t.Fatal("late callback blocked the actor")
	}
}

// offered reports whether the model is offered a tool.
func offered(a *App, name string) bool {
	return slices.ContainsFunc(a.pluginManifest.Tools, func(tool plugin.ToolDefinition) bool { return tool.Name == name })
}

// TestShippedAgentsYieldToTheConfiguration leaves the package out when asked to, or when a name it needs is taken.
func TestShippedAgentsYieldToTheConfiguration(t *testing.T) {
	status := `
wraith.commands.create("shipped", function()
  for _, row in ipairs(require("shroud").status().packages) do
    wraith.notify(row.name .. " is " .. tostring(row.state))
  end
end)`
	for name, tc := range map[string]struct{ configuration, ask, told string }{
		"disabled": {`require("shroud").setup({ { "erdajt/agents.wraith", enabled = false } })` + status, "/shipped", "agents.wraith is excluded"},
		"taken":    {`wraith.tools.register("fork",{description="mine",parameters={type="object"},run=function() end})`, "", "package agents.wraith did not load: "},
	} {
		t.Run(name, func(t *testing.T) {
			a := fixture(t)
			ready := shipped(t, a, tc.configuration)
			runWorkspace(t, a, ready, func(ctx context.Context, loop func(func() tea.Cmd)) error {
				polling := time.NewTicker(20 * time.Millisecond)
				defer polling.Stop()
				for {
					found := false
					loop(func() tea.Cmd {
						if found = strings.Contains(a.notice, tc.told); found || tc.ask == "" {
							return nil
						}
						return a.runCommand(tc.ask)
					})
					if found {
						return nil
					}
					select {
					case <-polling.C:
					case <-ctx.Done():
						return ctx.Err()
					}
				}
			})
			if offered(a, "agent") || offered(a, "send_message") || offered(a, "fork") != (name == "taken") || slices.ContainsFunc(a.pluginManifest.Commands, func(c plugin.Command) bool { return c.Name == "agents" }) {
				t.Fatalf("the package registered something it was told to leave: %+v", a.pluginManifest.Tools)
			}
		})
	}
}

// TestAPackageSaysWhyItDidNotLoad after a wrong setting: one in the notice, several by name, and each on its page.
func TestAPackageSaysWhyItDidNotLoad(t *testing.T) {
	for wrong, told := range map[string]string{
		`rift = { side_width = "wide" }`:                                           "package rift.wraith did not load: rift/init.lua:",
		`rift = { side_width = "wide" }, statusline = { latest_prompt = "never" }`: "2 packages did not load: rift.wraith, statusline.wraith · /shroud says why",
	} {
		a := fixture(t)
		a.width, a.height = 120, 40
		ready := shipped(t, a, `wraith.config.setup({ packages = { `+wrong+` } })`)
		runWorkspace(t, a, ready, func(ctx context.Context, loop func(func() tea.Cmd)) error {
			said := ""
			if err := settled(ctx, loop, func() bool { said = a.notice; return strings.HasPrefix(said, told) }); err != nil {
				return fmt.Errorf("%w: %s", err, said)
			}
			loop(func() tea.Cmd { return a.runCommand("shroud load rift.wraith") })
			if err := settled(ctx, loop, func() bool {
				said = a.notice
				return strings.Contains(said, "package rift.wraith: rift/init.lua:")
			}); err != nil {
				return fmt.Errorf("asked for again: %w: %s", err, said)
			}
			if !strings.Contains(said, "packages.rift.side_width") || strings.Contains(said, "/lua/") {
				t.Errorf("the notice reads %s", said)
			}
			loop(func() tea.Cmd { return a.runCommand("shroud") })
			return settled(ctx, loop, func() bool { return strings.Count(readerText(a), " · failed") == strings.Count(wrong, "{") })
		})
	}
}

// TestShippedPackageThatCannotBePreparedIsLeftOut keeps the rest of the configuration when a shipped checkout is
// damaged.
func TestShippedPackageThatCannotBePreparedIsLeftOut(t *testing.T) {
	a := fixture(t)
	shipped(t, a, "")
	checkouts, err := filepath.Glob(filepath.Join(a.Paths.Data, "bootstrap", "objects", "agents", "*"))
	if err != nil || len(checkouts) != 1 {
		t.Fatalf("the shipped package was not prepared once: %v %v", checkouts, err)
	}
	if err := os.WriteFile(filepath.Join(checkouts[0], "stray.lua"), nil, 0600); err != nil {
		t.Fatal(err)
	}

	r, err := LoadPlugin(t.Context(), a.Paths.Config, a.Config, a.Paths)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	m := r.Manifest()
	if len(m.Diagnostics) != 1 || !strings.Contains(m.Diagnostics[0], "shipped package left out: prepare agents") {
		t.Fatalf("the damaged package was not named: %q", m.Diagnostics)
	}
	if !slices.ContainsFunc(m.Commands, func(c plugin.Command) bool { return c.Name == "shroud" }) {
		t.Fatalf("the manager did not load without it: %+v", m.Commands)
	}
}
