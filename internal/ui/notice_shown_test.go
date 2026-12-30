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
	a.Session.Messages = []session.Message{{Role: "user", Content: "scan it"}, {Role: "assistant", Content: "```wraith-tool\n{\"tool\":\"extension\",\"name\":\"request_command\",\"arguments\":{\"command\":\"nmap -p- 10.0.0.5\",\"reason\":\"all ports\"}}\n```"}, {
		Role: "notice", Content: "the user did not run this request and asks for a change to it in the next message. command: nmap -p- 10.0.0.5", Shown: "the command was not run: you ask for a change to it",
	}}
	a.Prompt.Set("only the first thousand")
	a.submit()
	drain(t, a)

	text := shown(a)
	if !strings.Contains(text, "  ⎿ the command was not run: you ask for a change to it\n") || strings.Contains(text, "the user did not run") {
		t.Fatalf("the row speaks to the model:\n%s", text)
	}
	if !strings.Contains(told, "the user did not run this request and asks for a change to it in the next message. command: nmap -p- 10.0.0.5") || strings.Contains(told, "you ask for a change") {
		t.Fatalf("the model was not sent its own words alone:\n%s", told)
	}
	a.toggleThinking(2)
	if text = shown(a); !strings.Contains(text, "you ask for a change to it\n    the user did not run this request") {
		t.Fatalf("the opened row does not show what the model was told:\n%s", text)
	}
}
