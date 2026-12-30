package ui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/runner"
	"github.com/erdajt/wraith/internal/session"
)

// shipped loads the release's pinned packages over a configuration and returns the startup event to deliver.
// the model's context is made large: every shipped tool is described to it, and no step should wait to compact.
func shipped(t *testing.T, a *App, configuration string) tea.Cmd {
	t.Helper()
	if configuration != "" {
		if err := os.WriteFile(filepath.Join(a.Paths.Config, "init.lua"), []byte(configuration), 0600); err != nil {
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

// TestShippedAgentsForkBriefContinueAndList drives the agents package as shroud loads it, with nobody deciding on
// calls. with forty other saved conversations a scan reaches the agents only by reading every page.
func TestShippedAgentsForkBriefContinueAndList(t *testing.T) {
	a := fixture(t)
	ready := shipped(t, a, `require("shroud").setup({ { "erdajt/approval.wraith", enabled = false } })`)
	a.Session.Messages = []session.Message{{Role: "user", Content: "what listens on the host?"}, {Role: "assistant", Content: "ssh and http"}}
	if err := a.Store.Save(a.Session); err != nil {
		t.Fatal(err)
	}
	reply := func(all string) string {
		switch {
		case strings.Contains(all, "and the versions?"):
			return "openssh 9.6"
		case strings.Contains(all, "you are now a fork"):
			return "nothing else listens"
		case strings.Contains(all, "you are an agent"):
			return "three accounts"
		}
		return "noted"
	}
	modelCalls(a, reply)
	var forked, continued, briefed runner.Record
	var listed string
	runWorkspace(t, a, ready, func(ctx context.Context, loop func(func() tea.Cmd)) (err error) {
		if err = settled(ctx, loop, func() bool { return offered(a, "agent") && offered(a, "fork") && offered(a, "send_message") }); err != nil {
			return err
		}
		calls := []struct {
			record          *runner.Record
			tool, arguments string
		}{
			{&forked, "fork", `{"description":"check other ports","prompt":"look for anything else"}`},
			{&continued, "send_message", ""},
			{&briefed, "agent", `{"description":"count accounts","prompt":"count the accounts in /etc/passwd"}`},
		}
		for _, step := range calls {
			var job string
			loop(func() (cmd tea.Cmd) {
				if step.tool == "send_message" {
					step.arguments = `{"to":"Check Other Ports","message":"and the versions?"}`
				}
				job, cmd = call(t, a, step.tool, step.arguments)
				return cmd
			})
			if *step.record, err = finished(ctx, a, job); err != nil {
				return err
			}
			if err = settled(ctx, loop, func() bool { return turnOver(a)() && slices.Contains(a.Session.DeliveredRuns, job) }); err != nil {
				return err
			}
		}
		for range 40 {
			if err = a.Store.Save(session.New("test-model")); err != nil {
				return err
			}
		}
		loop(func() tea.Cmd { return a.runCommand("/agents") })
		return settled(ctx, loop, func() bool {
			if reader := a.inputReader(); reader != nil {
				listed = reader.Buffer.String()
			}
			return listed != ""
		})
	})

	fork, err := a.Store.Load(started(t, a, forked))
	if err != nil || fork.Parent != a.Session.ID || fork.Label != "check other ports" || len(fork.Messages) != 7 {
		t.Fatalf("the fork was not saved under its parent with its label: %+v %v", fork, err)
	}
	if fork.Messages[0].Content != "what listens on the host?" || !strings.Contains(fork.Messages[2].Content, "you are now a fork") || fork.Messages[3].Content != "look for anything else" {
		t.Fatalf("the fork did not start from the conversation that made it: %+v", fork.Messages)
	}
	if fork.Messages[5].Content != "and the versions?" || !strings.HasSuffix(continued.Output, "openssh 9.6\n") {
		t.Fatalf("the message did not continue the fork: %q %+v", continued.Output, fork.Messages)
	}
	agent, err := a.Store.Load(started(t, a, briefed))
	if err != nil || len(agent.Messages) != 3 || !strings.Contains(agent.Messages[0].Content, "you are an agent") || agent.Messages[1].Content != "count the accounts in /etc/passwd" {
		t.Fatalf("the agent did not start with its brief alone: %+v %v", agent.Messages, err)
	}
	if !strings.HasSuffix(briefed.Output, "three accounts\n") {
		t.Fatalf("the agent did not report: %q", briefed.Output)
	}
	if !strings.Contains(listed, "○ check other ports  at rest") || !strings.Contains(listed, "○ count accounts     at rest") || !strings.Contains(listed, "2 agents") {
		t.Fatalf("the page of agents did not name both: %q", listed)
	}
	if !unasked(a, "agent") || !unasked(a, "fork") || !unasked(a, "send_message") {
		t.Fatal("starting or steering an agent still asks for approval")
	}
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
		"taken":    {`wraith.tools.register("fork",{description="mine",parameters={type="object"},run=function() end})`, "", "package agents.wraith: "},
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
