package ui

import (
	"net/http"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// hanging answers no request until it is cancelled.
func hanging(a *App) {
	a.Client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
		<-r.Context().Done()
		return nil, r.Context().Err()
	})
}

// TestEscapeTwiceInNormalModeEndsTheReplyAndStopsTheAgents cancels on the second escape of two pressed in normal
// mode, not on the one that leaves insert mode, and not at all with the setting off.
func TestEscapeTwiceInNormalModeEndsTheReplyAndStopsTheAgents(t *testing.T) {
	escape := tea.KeyMsg{Type: tea.KeyEsc}
	a := fixture(t)
	hanging(a)
	agent := begin(t, a, conversationSpec{Prompt: "work for a long time", Label: "scout"})
	a.Prompt.Set("a question")
	a.submit()
	admitted(t, a, agent)
	admitted(t, a, a.conversation)
	if !a.busy || !agent.busy {
		t.Fatal("nothing was running")
	}

	a.Prompt.Mode = "insert"
	a.key(escape)
	a.key(escape)
	if !a.busy || agent.ending != "" {
		t.Fatal("the escape that left insert mode counted as the first of two")
	}
	a.Config.EscapeCancels = false
	a.key(escape)
	if !a.busy || agent.ending != "" {
		t.Fatal("escape cancelled with the setting off")
	}
	a.Config.EscapeCancels = true
	a.key(escape)
	a.lastEscape = time.Now().Add(-time.Hour)
	a.key(escape)
	if !a.busy || agent.ending != "" {
		t.Fatal("two escapes far apart cancelled")
	}

	a.key(escape)
	if agent.ending == "" || a.notice != "cancelled · 1 conversation beside yours stopped" {
		t.Fatalf("the second escape did not stop the agent: %q", a.notice)
	}
	pump(t, a, "the reply and the agent to end", func() bool { return !a.busy && len(a.background) == 0 })
	if !a.agentStopped {
		t.Fatal("the turn is free to start again from the agent's report")
	}
}

// TestCancelStopsTheAgentsToo makes /cancel what escape twice is.
func TestCancelStopsTheAgentsToo(t *testing.T) {
	a := fixture(t)
	hanging(a)
	agent := begin(t, a, conversationSpec{Prompt: "work for a long time", Label: "scout"})
	a.runCommand("/cancel")
	if agent.ending == "" {
		t.Fatal("/cancel left the agent working")
	}
	pump(t, a, "the agent to end", func() bool { return len(a.background) == 0 })
}
