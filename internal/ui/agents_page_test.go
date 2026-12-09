package ui

import (
	"net/http"
	"os"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/distribution"
	"github.com/erdajt/wraith/internal/plugin"
)

// agentsPageApp attaches the page of the distributed agents package to an isolated ui fixture.
func agentsPageApp(t *testing.T) *App {
	t.Helper()
	directory := os.Getenv("WRAITH_AGENTS_SOURCE")
	if directory == "" {
		selected, err := distribution.Prepare(t.Context(), "agents", t.TempDir(), 2)
		if err != nil {
			t.Fatal(err)
		}
		directory = selected.Path
	}
	a := pluginFixture(t, `local page=require("wraith.agents.page").new({keys={refresh="R"}})
wraith.commands.create("agents",page.toggle)`, plugin.PackageRoot{Directory: directory, Namespaces: []string{"wraith.agents"}})
	a.width, a.height = 120, 40
	return a
}

// TestThePageOfAgentsListsOpensAndStopsThem shows every agent of the conversation with what it is doing in one
// floating window, stops the one under the cursor, goes into it and leads back, and gives way to a shell.
func TestThePageOfAgentsListsOpensAndStopsThem(t *testing.T) {
	a := agentsPageApp(t)
	// the agent's request stays out until it is stopped.
	a.Client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
		<-r.Context().Done()
		return nil, r.Context().Err()
	})
	mine := a.conversation
	applyPluginEvents(t, a, a.runCommand("agents"))
	if reader := a.inputReader(); reader == nil || !strings.Contains(reader.Buffer.String(), "no agents yet") || !strings.Contains(reader.Buffer.String(), "⌂ your conversation · on screen") {
		t.Fatalf("the page of a conversation without agents is missing: %q", a.notice)
	}
	applyPluginEvents(t, a, a.key(key("q")))
	if index := a.plugins.Surfaces().Index(); len(index.Windows) != 0 {
		t.Fatalf("q left the page open: %+v", index.Windows)
	}

	c := begin(t, a, conversationSpec{Prompt: "go", Label: "scout"})
	applyPluginEvents(t, a, a.runCommand("agents"))
	reader := a.inputReader()
	if reader == nil || !strings.HasPrefix(reader.Buffer.String(), "● scout  working") || !strings.Contains(reader.Buffer.String(), "1 agent · 1 working") {
		t.Fatalf("the page does not show a working agent first: %q", reader.Buffer.String())
	}
	if index := a.plugins.Surfaces().Index(); len(index.Windows) != 1 || index.Windows[0].Kind != "float" || index.Windows[0].Position != "center" {
		t.Fatalf("the page is not one window in the middle: %+v", index.Windows)
	}

	applyPluginEvents(t, a, a.key(key("x")))
	pump(t, a, "the agent's end", func() bool { return c.ended })
	applyPluginEvents(t, a, a.key(key("R")))
	if text := a.inputReader().Buffer.String(); !strings.HasPrefix(text, "○ scout  at rest") {
		t.Fatalf("a stopped agent is still shown at work: %q", text)
	}

	applyPluginEvents(t, a, a.key(tea.KeyMsg{Type: tea.KeyEnter}))
	if a.home != mine || a.shown.Session.ID != c.Session.ID || len(a.plugins.Surfaces().Index().Windows) != 0 {
		t.Fatalf("enter did not go into the agent and close the page: %q", a.notice)
	}
	applyPluginEvents(t, a, a.runCommand("agents"))
	if text := a.inputReader().Buffer.String(); !strings.Contains(text, "at rest · on screen") || strings.Contains(text, "your conversation · on screen") {
		t.Fatalf("the page does not say which conversation is on screen: %q", text)
	}
	a.key(key("j"))
	applyPluginEvents(t, a, a.key(tea.KeyMsg{Type: tea.KeyEnter}))
	if a.shown != mine || a.home != nil {
		t.Fatalf("the row of the user's conversation did not lead back: %q", a.notice)
	}

	applyPluginEvents(t, a, a.runCommand("agents"))
	if a.closePages(""); len(a.plugins.Surfaces().Index().Windows) != 0 || a.inputReader() != nil {
		t.Fatal("a shell that opens does not close the page under it")
	}
}
