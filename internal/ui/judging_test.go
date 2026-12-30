package ui

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/session"
)

// judged answers the check's own call with verdict and every other call as the assistant, and records both.
func judged(t *testing.T, a *App, verdict string) (checks, calls *[]string) {
	t.Helper()
	checks, calls = &[]string{}, &[]string{}
	a.Client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
		var body ollama.Request
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			return nil, err
		}
		last := body.Messages[len(body.Messages)-1].Content
		if strings.HasPrefix(body.Messages[0].Content, "You review one action") {
			*checks = append(*checks, last)
			if verdict == "" {
				return nil, errors.New("the check is unreachable")
			}
			reply, _ := json.Marshal(verdict)
			return response(`{"done":true,"message":{"role":"assistant","content":` + string(reply) + `}}`), nil
		}
		*calls = append(*calls, last)
		return response(`{"done":true,"message":{"role":"assistant","content":"noted"}}`), nil
	})
	return checks, calls
}

// auto puts a workspace in auto mode with one thing the user asked for.
func auto(t *testing.T, a *App) {
	t.Helper()
	a.runCommand("/mode auto")
	if a.mode() != "auto" {
		t.Fatalf("auto mode is not on: %q", a.notice)
	}
	a.Session.Messages = []session.Message{{Role: "user", Content: "print a greeting in the lab directory"}}
	a.generation, a.agentStopped = session.ID(), false
}
