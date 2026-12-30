package ui

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/erdajt/wraith/internal/session"
)

// TestTurnEndsAtTheToolCallLimit refuses a call past the limit in words both readers get, never while a gate puts calls
// to the user and not where the limit is off, and starts a new count when the user asks again.
func TestTurnEndsAtTheToolCallLimit(t *testing.T) {
	a := askingApp(t)
	a.toolCalls = a.Config.Execution.ToolCalls
	asksAbout(t, a, "alpha")
	if a.asking() == nil || strings.Contains(a.notice, "tool call limit") {
		t.Fatalf("a turn whose calls the user decides on has a limit: %q", a.notice)
	}

	a = pluginFixture(t, gatedTools)
	a.gates = nil
	var asks atomic.Bool
	seen := modelCalls(a, func(string) string {
		if asks.Swap(false) {
			return worksOn
		}
		return "noted"
	})
	a.generation, a.agentStopped = session.ID(), false
	a.toolCalls, a.Config.Execution.ToolCalls = 150, 0
	makes(a, "work", gatedCalls["work"])
	if len(a.jobs.Snapshot()) != 1 {
		t.Fatalf("a call was refused although the limit is off: %q", a.notice)
	}
	pump(t, a, "the reply", func() bool { return len(seen) == 1 && !a.busy })

	a.toolCalls, a.Config.Execution.ToolCalls = 150, 150
	makes(a, "work", gatedCalls["work"])
	if len(a.jobs.Snapshot()) != 0 || a.agentStopped || !strings.Contains(a.notice, "tool call limit") {
		t.Fatalf("the call passed the limit, or the turn was stopped for good: %q", a.notice)
	}
	last := a.Session.Messages[len(a.Session.Messages)-1]
	if !last.Notice() || !strings.Contains(last.Content, "was not made: this turn has made its 150 tool calls") {
		t.Fatalf("the conversation does not say why the call went nowhere: %+v", last)
	}

	asks.Store(true)
	a.runCommand("/retry")
	if a.agentStopped || a.toolCalls != 0 {
		t.Fatal("asking again did not give the turn a new allowance")
	}
	pump(t, a, "the reply", func() bool { return len(seen) == 3 && !a.busy })
}

// TestPromptOverAPendingRequestTellsTheModel records that the request was set aside, ahead of the new prompt.
func TestPromptOverAPendingRequestTellsTheModel(t *testing.T) {
	a := fixture(t)
	a.Client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
		return response(`{"done":true,"message":{"role":"assistant","content":"understood"}}`), nil
	})
	a.generation, a.agentStopped = session.ID(), false
	a.Session.Messages = []session.Message{{Role: "user", Content: "look around"}, {Role: "assistant", Call: &session.Call{ID: "call_1", Name: "request_command", Arguments: json.RawMessage(`{"command":"id","reason":"test"}`)}}}
	a.proposal = &proposal{Command: "id", Reason: "test", Continue: true}
	a.Prompt.Set("do something else instead")
	a.submit()
	drain(t, a)

	if m := a.Session.Messages; len(m) != 5 || !m[2].Notice() || !strings.Contains(m[2].Content, "the last request was not run") || m[2].Call == nil || m[2].Call.ID != m[1].Call.ID || m[3].Content != "do something else instead" || m[4].Content != "understood" {
		t.Fatalf("the model is not told its request was set aside: %+v", a.Session.Messages)
	}
	if a.proposal != nil {
		t.Fatal("the set-aside request is still pending")
	}
}

func TestCancelledStreamCannotOfferExecutionOrResumeTools(t *testing.T) {
	for _, content := range []string{
		"```wraith-run\n{\"command\":\"printf late\",\"reason\":\"queued response\"}\n```",
		"```wraith-tool\n{\"tool\":\"extension\",\"name\":\"lookup\",\"arguments\":{}}\n```",
	} {
		t.Run(content, func(t *testing.T) {
			a := fixture(t)
			a.busy = true
			a.stopAgent("user")
			a.receive(streamMsg{Final: true, Chunk: said(content)})

			if a.proposal != nil || a.taken() != nil || a.busy || a.toolCalls != 0 {
				t.Fatal("cancelled turn continued")
			}

			if n := len(a.Session.Messages); n > 0 && !a.Session.Messages[n-1].Interrupted {
				t.Fatal("cancelled response not marked interrupted")
			}
		})
	}
}

// TestCancelWithNothingInFlightLeavesTheTurnAlone keeps a stray cancel from silencing later completions,
// while a cancel over a pending tool call still ends the turn.
func TestCancelWithNothingInFlightLeavesTheTurnAlone(t *testing.T) {
	a := fixture(t)
	a.generation, a.agentStopped = session.ID(), false
	a.cancelInput()
	a.runCommand("/cancel")
	if a.agentStopped {
		t.Fatal("a cancel with nothing in flight stopped the turn")
	}
	a.queueCalls([]session.Call{{Name: "lookup", Arguments: []byte(`{}`)}})
	a.cancelInput()
	if !a.agentStopped || a.taken() != nil {
		t.Fatal("a cancel over a pending tool call did not end the turn")
	}
}
