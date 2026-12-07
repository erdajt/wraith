package ui

import (
	"errors"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/plugin"
)

// admissionFixture exposes callback ownership data through a real local runtime.
func admissionFixture(t *testing.T) *App {
	t.Helper()
	return pluginFixture(t, `
wraith.commands.create("probe", function(ctx)
	if ctx.argument == "fail" then
		error("callback failed after admission")
	end
	wraith.notify(wraith.json.encode({
		target = ctx.target,
		input = ctx.input,
		surfaces = ctx.surfaces,
		argument = ctx.argument,
		prompt = ctx.prompt,
	}))
	wraith.prompt.set("accepted callback")
end)
wraith.commands.create("hold", function()
	wraith.commands.create("temporary", function() end)
end)
`)
}

// admissionInput constructs input once and returns its actual submission route.
func admissionInput(a *App, route, line string) func() tea.Cmd {
	if route == "direct" {
		return func() tea.Cmd { return a.runCommand(line) }
	}
	if route == "colon" {
		a.Prompt.Mode = "normal"
		a.key(key(":"))
		a.command = line
	} else {
		a.Prompt.Set("/" + line)
	}
	return func() tea.Cmd {
		if route == "submit" {
			return a.key(tea.KeyMsg{Type: tea.KeyCtrlS})
		}
		return a.key(tea.KeyMsg{Type: tea.KeyEnter})
	}
}

// fillAdmissionQueue holds publication while ordinary requests consume the bounded runtime queue.
func fillAdmissionQueue(t *testing.T, a *App) func() {
	t.Helper()
	cmd := a.runAction("command.hold", "")
	if cmd == nil {
		t.Fatalf("hold command was not queued: %s", a.notice)
	}
	held := cmd().(pluginResultMsg).Result
	if held.Err != nil || held.Manifest == nil {
		t.Fatalf("hold command did not stage publication: %+v", held)
	}
	var queued []<-chan plugin.Result
	full := false
	for range 1024 {
		pending, err := a.plugins.Submit("", "test.admission", nil, a.Config)
		if errors.Is(err, plugin.ErrQueueFull) {
			full = true
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		queued = append(queued, pending)
	}
	if !full {
		t.Fatal("held actor did not fill the command queue")
	}
	return func() {
		if err := a.plugins.Acknowledge(held.Revision, false); err != nil {
			t.Fatal(err)
		}
		for _, pending := range queued {
			select {
			case result := <-pending:
				if result.Err != nil {
					t.Fatal(result.Err)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("command queue did not drain after publication rejection")
			}
		}
	}
}
