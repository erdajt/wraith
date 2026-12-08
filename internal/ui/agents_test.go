package ui

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/runner"
	"github.com/erdajt/wraith/internal/session"
)

// TestBundledAgentsForkReportAndContinue drives the agents extension as it loads with no init.lua.
func TestBundledAgentsForkReportAndContinue(t *testing.T) {
	a := fixture(t)
	r, err := LoadPlugin(t.Context(), a.Paths.Config, a.Config, a.Paths)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Close)
	a.plugins, a.pluginManifest = r, r.Manifest()
	a.Config = a.pluginManifest.Config
	a.actions = a.pluginActions(a.pluginManifest)
	a.Config.Execution.Mode = "agent"
	a.Session.Messages = []session.Message{{Role: "user", Content: "what listens on the host?"}, {Role: "assistant", Content: "ssh and http"}}
	if err := a.Store.Save(a.Session); err != nil {
		t.Fatal(err)
	}
	seen := modelCalls(a, func(all string) string {
		switch {
		case strings.Contains(all, "and the versions?"):
			return "openssh 9.6"
		case strings.Contains(all, "you are now a fork"):
			return "nothing else listens"
		}
		return "noted"
	})

	job, first := call(t, a, "agent", `{"description":"check other ports","prompt":"look for anything else","fork":true}`)
	var report, again runner.Record
	var id string
	var listed []plugin.DialogItem
	runWorkspace(t, a, first, func(ctx context.Context, loop func(func() tea.Cmd)) (err error) {
		if report, err = finished(ctx, a, job); err != nil {
			return err
		}
		if err = sent(ctx, seen, "replied\n\nnothing else listens"); err != nil {
			return err
		}
		id = strings.TrimSuffix(strings.TrimPrefix(strings.SplitN(report.Output, "\n", 2)[0], "conversation "), " replied")
		if err = idle(ctx, a, loop); err != nil {
			return err
		}
		loop(func() (cmd tea.Cmd) {
			job, cmd = call(t, a, "send_message", `{"to":"`+id+`","message":"and the versions?"}`)
			return cmd
		})
		if again, err = finished(ctx, a, job); err != nil {
			return err
		}
		if err = idle(ctx, a, loop); err != nil {
			return err
		}
		loop(func() tea.Cmd { return a.runCommand("/agents") })
		for polling := time.NewTicker(5 * time.Millisecond); ; {
			loop(func() tea.Cmd {
				if a.pluginDialog != nil {
					listed = a.pluginDialog.spec.Items
				}
				return nil
			})
			if listed != nil {
				return nil
			}
			select {
			case <-polling.C:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	})
	saved, err := a.Store.Load(id)
	if err != nil || saved.Parent != a.Session.ID || saved.Label != "check other ports" {
		t.Fatalf("the fork was not saved under its parent with its label: %+v %v", saved, err)
	}
	told := slices.IndexFunc(saved.Messages, func(m session.Message) bool {
		return m.Role == "notice" && strings.Contains(m.Content, "you are now a fork")
	})
	if told < 2 || saved.Messages[0].Content != "what listens on the host?" || len(saved.Messages) != told+5 {
		t.Fatalf("the fork did not start from the conversation that made it: %+v", saved.Messages)
	}
	rest := saved.Messages[told+1:]
	if rest[0].Content != "look for anything else" || rest[2].Content != "and the versions?" || !strings.HasSuffix(again.Output, "openssh 9.6\n") {
		t.Fatalf("the message did not continue the agent: %q %+v", again.Output, rest)
	}

	if len(listed) != 1 || listed[0].ID != id || listed[0].Label != "check other ports" {
		t.Fatalf("the agents list did not name the fork: %+v", listed)
	}
}
