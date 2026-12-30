package ui

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/erdajt/wraith/internal/ollama"
)

func TestModelExtensionRequestRequiresApprovalAndReturnsRedactedEvidence(t *testing.T) {
	a := askingApp(t, echoExtension)
	a.environmentCommand("set TARGET=private.example", false)
	a.popup = nil
	a.Client = a.providerClient(a.Config)
	a.Info.Capabilities = []string{"tools"}
	calls, continued := 0, make(chan string, 1)
	a.Client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
		calls++
		var request ollama.Request
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
		}
		if len(request.Tools) != 1 || request.Tools[0].Function.Name != "inspect" {
			t.Errorf("extension missing from catalog: %+v", request.Tools)
		}
		if calls > 1 {
			continuation := ""
			for _, message := range request.Messages {
				if strings.Contains(message.Content, "command result") {
					continuation = message.Content
				}
			}
			continued <- continuation
			return response(`{"done":true,"done_reason":"stop","message":{"content":"finished"}}`), nil
		}
		return response(`{"message":{"tool_calls":[{"function":{"name":"inspect","arguments":{"message":"wraith::TARGET"}}}]}}` + "\n" + `{"done":true,"done_reason":"stop"}`), nil
	})
	a.Prompt.Set("inspect the configured target")
	a.submit()
	pump(t, a, "the question", func() bool { return a.asking() != nil })
	if len(a.jobs.Snapshot()) != 0 {
		t.Fatalf("the call ran before the user decided: %s", a.notice)
	}
	picks(t, a, a.conversation, "run")
	pump(t, a, "the job", func() bool { return len(a.jobs.Snapshot()) == 1 })
	id := a.jobs.Snapshot()[0].Record.ID
	pump(t, a, "the reply to the result", func() bool { return len(continued) == 1 && !a.busy })
	continuation := <-continued
	if continuation == "" || !strings.Contains(continuation, "id: "+id[:8]+"\ntool: inspect · wraith::TARGET\n") || !strings.Contains(continuation, "wraith::TARGET") || strings.Contains(continuation, "private.example") || !strings.Contains(continuation, "progress") {
		t.Fatalf("tool evidence lost identity or privacy: %q", continuation)
	}
}
