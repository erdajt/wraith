package ui

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/session"
)

// TestAnAgentComesOnScreenAndTheUserTalksToIt opens a working agent in place of the user's conversation, which
// keeps what it has: what the user sends goes to the agent, at work or woken from its rest, and the way back
// leaves the user's conversation as it was.
func TestAnAgentComesOnScreenAndTheUserTalksToIt(t *testing.T) {
	a := fixture(t)
	a.focus = "chat"
	seen := replies(a, func(all string) string {
		switch {
		case strings.Contains(all, "once more"):
			return "third reply"
		case strings.Contains(all, "and another thing"):
			return "second reply"
		}
		return "first reply"
	})
	a.Session.Messages = []session.Message{{Role: "user", Content: "question on screen"}}
	mine := a.conversation
	c := begin(t, a, conversationSpec{Prompt: "first", Label: "scout"})
	admitted(t, a, c)

	a.runCommand("resume " + c.Session.ID)
	if a.shown != c || a.conversation != c || a.home != mine {
		t.Fatalf("a working agent did not come on screen: %q", a.notice)
	}
	if text := ansi.Strip(a.View()); !strings.Contains(text, "scout · working") || strings.Contains(text, "question on screen") {
		t.Fatalf("the screen does not show the agent's conversation as an agent's:\n%s", text)
	}
	if a.runCommand("clear"); a.shown != c || !strings.Contains(a.notice, "belongs to your own conversation") || len(mine.Session.Messages) != 1 {
		t.Fatalf("a command for the user's conversation ran on an agent: %q", a.notice)
	}

	a.Prompt.Set("and another thing")
	a.submit()
	if len(c.queued) != 1 || a.Prompt.String() != "" || len(mine.queued) != 0 {
		t.Fatalf("what the user sent did not go to the agent on screen: %q", a.notice)
	}
	if report := ended(t, a, c); report.Reply != "second reply" {
		t.Fatalf("the agent did not answer the user before it reported: %+v", report)
	}
	if text := ansi.Strip(a.View()); a.shown != c || !strings.Contains(text, "scout · at rest") || !strings.Contains(text, "second reply") {
		t.Fatalf("an agent that ended left the screen or lost its words:\n%s", text)
	}

	a.Prompt.Set("once more")
	a.submit()
	woken := a.shown
	if woken == c || woken.Session.ID != c.Session.ID || a.background[c.Session.ID] != woken || a.home != mine {
		t.Fatalf("a prompt did not wake the agent at rest: %q", a.notice)
	}
	pump(t, a, "the woken agent's rest", func() bool { return woken.ended })
	if text := shown(a); !strings.Contains(text, "third reply") || len(*seen) != 3 {
		t.Fatalf("the woken agent did not answer on screen (%d calls):\n%s", len(*seen), text)
	}

	a.runCommand("resume")
	if a.shown != mine || a.home != nil || len(mine.Session.Messages) != 1 || !strings.Contains(shown(a), "question on screen") {
		t.Fatalf("the way back did not lead to the user's conversation as it was: %q", a.notice)
	}
}

// TestAnAgentOnScreenTakesAModelOfItsOwn gives the agent the model the user picks for it, leaves the user's own
// conversation and the saved choice alone, and keeps the agent's model when it is woken.
func TestAnAgentOnScreenTakesAModelOfItsOwn(t *testing.T) {
	a := fixture(t)
	a.focus = "chat"
	var mu sync.Mutex
	var asked []string
	a.Client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
		var body ollama.Request
		if r.Body != nil {
			_ = json.NewDecoder(r.Body).Decode(&body)
		}
		switch r.URL.Path {
		case "/api/show":
			return response(`{"capabilities":["completion"],"model_info":{"family.context_length":32768}}`), nil
		case "/api/tags":
			return response(`{"models":[{"name":"test-model"},{"name":"small-model"}]}`), nil
		}
		mu.Lock()
		asked = append(asked, body.Model)
		mu.Unlock()
		return response(`{"done":true,"message":{"role":"assistant","content":"done"}}`), nil
	})
	mine, saved := a.conversation, a.Config.Model
	c := begin(t, a, conversationSpec{Prompt: "first", Label: "scout"})
	ended(t, a, c)
	a.runCommand("resume " + c.Session.ID)

	a.Update(a.runCommand("model")())
	if a.popup == nil || a.popup.Kind != "models" || !strings.Contains(a.popup.Title, "a model for scout") || a.popup.Hints != "" {
		t.Fatalf("the models are not offered for the agent: %+v · %q", a.popup, a.notice)
	}
	a.popup.Index = slices.IndexFunc(a.popup.Items, func(i item) bool { return i.Value == "small-model" })
	loaded := a.menuKey(tea.KeyMsg{Type: tea.KeyEnter})
	if a.Session.Model != "small-model" || mine.Session.Model != saved || a.Config.Model != saved || !strings.Contains(a.notice, "scout answers with small-model") {
		t.Fatalf("the agent's model is %q, the user's %q, the saved one %q: %q", a.Session.Model, mine.Session.Model, a.Config.Model, a.notice)
	}
	if loaded != nil {
		a.Update(loaded())
	}
	if a.runCommand("provider"); !strings.Contains(a.notice, "belongs to your own conversation") {
		t.Fatalf("the provider of the workspace was offered on an agent: %q", a.notice)
	}

	pump(t, a, "the model", func() bool { return !a.loading })
	a.Prompt.Set("once more")
	a.submit()
	woken := a.shown
	if woken.Session.ID != c.Session.ID {
		t.Fatalf("the agent was not woken: %q", a.notice)
	}
	pump(t, a, "the woken agent's rest", func() bool { return woken.ended })
	a.width = 140
	a.runCommand("resume")
	if header := strings.Split(ansi.Strip(a.View()), "\n")[0]; !strings.Contains(header, mine.Session.Model) || strings.Contains(header, "small-model") || strings.Contains(header, "scout") {
		t.Fatalf("root header retained the agent's identity: %q", header)
	}
	a.runCommand("resume " + woken.Session.ID)
	if header := strings.Split(ansi.Strip(a.View()), "\n")[0]; !strings.Contains(header, "scout") || !strings.Contains(header, "small-model") {
		t.Fatalf("returning to the agent lost its header identity: %q", header)
	}
	mu.Lock()
	defer mu.Unlock()
	if last := asked[len(asked)-1]; last != "small-model" || woken.Session.Model != "small-model" {
		t.Fatalf("the woken agent answered with %q", last)
	}
}
