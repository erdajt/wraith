package ui

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/plugin"
)

// cleanupRoutingFixture supplies an unknown typed notice from a real runtime without creating cleanup authority.
func cleanupRoutingFixture(t *testing.T) (*App, *plugin.Invocation, pluginInvocationMsg) {
	t.Helper()
	a := pluginFixture(t, `wraith.providers.register("custom", {
	models = function() end,
	show = function() end,
	chat = function()
		wraith.notify("complete")
	end,
})
wraith.commands.create("hold", function()
	wraith.commands.create("temporary", function() end)
end)`)
	call, ordinary := uiInvocation(t, a)
	prefix, _, ok := strings.Cut(ordinary.Start.ID, ".invocation.")
	if !ok {
		t.Fatal("native invocation did not provide its runtime identity")
	}
	return a, call, pluginInvocationMsg{Runtime: a.plugins, Start: plugin.InvocationStart{
		ID: "lua.cleanup." + prefix + ".1", Delivery: plugin.InvocationCleanup,
	}}
}

// awaitCleanupMessage bounds UI command waits so a missing watcher or retry cannot hang a test.
func awaitCleanupMessage(t *testing.T, command tea.Cmd) tea.Msg {
	t.Helper()
	if command == nil {
		t.Fatal("cleanup routing returned no command")
	}
	finished := make(chan tea.Msg, 1)
	go func() { finished <- command() }()
	select {
	case message := <-finished:
		return message
	case <-time.After(3 * time.Second):
		t.Fatal("cleanup routing did not yield a message")
		return nil
	}
}

// runCleanupWatcherProbe sends a real provider start through the watcher returned by the cleanup path.
func runCleanupWatcherProbe(t *testing.T, a *App, watcher tea.Cmd) {
	t.Helper()
	d := a.pluginManifest.Providers[0]
	call, err := a.plugins.BeginInvocation(t.Context(), plugin.InvocationRequest{Binding: plugin.InvocationBinding{
		Kind: "provider", Name: d.Name, Method: "chat", Owner: d.Owner, Lease: d.Lease, Callback: d.Chat, Revision: d.Revision,
	}, Data: json.RawMessage(`{}`)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(call.Close)
	runScheduledProgram(t, a, watcher)
	if a.notice != "complete" {
		t.Fatal("cleanup watcher did not resume ordinary provider delivery")
	}
}
