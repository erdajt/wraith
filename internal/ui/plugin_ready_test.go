package ui

import (
	"slices"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/plugin"
)

// TestStartupRegistrationsOutliveEarlyTyping keeps what the ready event and a deferred callback register
// when the draft changes while each is in flight, and still drops their writes to that draft.
func TestStartupRegistrationsOutliveEarlyTyping(t *testing.T) {
	a := pluginFixture(t, `wraith.events.on("ready", function()
	wraith.commands.create("first", function() end)
	wraith.schedule(function()
		wraith.commands.create("second", function() end)
		wraith.prompt.set("overwritten")
	end)
end)`)
	typed := ""
	var step func(cmd tea.Cmd)
	step = func(cmd tea.Cmd) {
		if cmd == nil {
			return
		}
		switch msg := cmd().(type) {
		case tea.BatchMsg:
			for _, child := range msg {
				step(child)
			}
		case pluginResultMsg, pluginScheduledMsg:
			if _, result := msg.(pluginResultMsg); result {
				typed += "x"
				a.Prompt.Set(typed)
			}
			_, next := a.Update(msg)
			step(next)
		}
	}
	step(a.announceReady())

	for _, name := range []string{"first", "second"} {
		if !slices.ContainsFunc(a.pluginManifest.Commands, func(c plugin.Command) bool { return c.Name == name }) {
			t.Fatalf("typing during startup undid %q: %q", name, a.notice)
		}
	}
	if a.Prompt.String() != "xx" {
		t.Fatalf("a deferred callback wrote over what was typed: %q", a.Prompt.String())
	}
}
