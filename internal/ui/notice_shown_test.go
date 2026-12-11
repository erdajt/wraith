package ui

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/erdajt/wraith/internal/session"
)

// TestANoticeWordedForTheModelHasALineForTheUser draws a notice that speaks to the model as a row in the user's
// own terms, folds what the model was told under it, and sends the model only its own words.
func TestANoticeWordedForTheModelHasALineForTheUser(t *testing.T) {
	a := fixture(t)
	a.focus = "chat"
	var told string
	a.Client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
		raw, _ := io.ReadAll(r.Body)
		told = string(raw)
		return response(`{"done":true,"message":{"role":"assistant","content":"scanning fewer ports"}}`), nil
	})
	a.generation, a.agentStopped = session.ID(), false
	a.Session.Messages = []session.Message{{Role: "user", Content: "scan it"}, {Role: "assistant", Content: "```wraith-run\n{\"command\":\"nmap -p- 10.0.0.5\",\"reason\":\"all ports\"}\n```"}}
	a.proposal = &proposal{Command: "nmap -p- 10.0.0.5", Reason: "all ports", Continue: true, revising: true}
	a.Prompt.Set("only the first thousand")
	a.submit()
	drain(t, a)

	text := shown(a)
	if !strings.Contains(text, "  ⎿ the command was not run: you ask for a change to it · +1 line\n") || strings.Contains(text, "the user did not run") {
		t.Fatalf("the row speaks to the model:\n%s", text)
	}
	if !strings.Contains(told, "the user did not run this request and asks for a change to it in the next message. command: nmap -p- 10.0.0.5") || strings.Contains(told, "you ask for a change") {
		t.Fatalf("the model was not sent its own words alone:\n%s", told)
	}
	a.toggleThinking(2)
	if text = shown(a); !strings.Contains(text, "you ask for a change to it\n    the user did not run this request") {
		t.Fatalf("the opened row does not show what the model was told:\n%s", text)
	}

	a.proposal = &proposal{Command: "rm -rf  build", Continue: true}
	a.declineCommand()
	if last := a.Session.Messages[len(a.Session.Messages)-1]; last.Shown != "you declined the command rm -rf build" || last.Content != "the user declined the command rm -rf build; it was not executed." {
		t.Fatalf("a declined command: %+v", last)
	}
}
