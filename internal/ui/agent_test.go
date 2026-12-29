package ui

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/erdajt/wraith/internal/contextual"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/session"
)

func TestAgentApprovesRunsAndContinuesWithEvidence(t *testing.T) {
	a := fixture(t)
	a.Config.Execution.AutoShare = "on"
	calls := 0
	a.Client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
		var req ollama.Request
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatal(err)
		}

		calls++
		content := "```wraith-run\n{\"command\":\"printf evidence\",\"reason\":\"inspect local output\"}\n```"
		if calls == 2 {
			last := req.Messages[len(req.Messages)-1].Content
			if !strings.Contains(last, "output (1 line):\nevidence") || strings.Contains(last, "background") {
				t.Errorf("waited command did not return its output as one result: %s", last)
			}
			content = "verified the command output"
		}

		b, _ := json.Marshal(ollama.Response{Done: true, Message: session.Message{Role: "assistant", Content: content}})
		return response(string(b)), nil
	})
	a.Prompt.Set("inspect local output")
	a.submit()
	drain(t, a)

	if calls != 1 || a.popup == nil || a.popup.Kind != "approval" || a.busy {
		t.Fatal("model request did not stop for approval")
	}

	a.approvalAction("run")
	finishJobs(t, a)

	if calls != 2 || a.Session.Messages[len(a.Session.Messages)-1].Content != "verified the command output" {
		t.Fatalf("continuation failed: %s", a.notice)
	}
}

// TestTurnEndsAtTheToolCallLimit refuses a request past the limit in words both readers get, never in manual mode
// and not where the limit is off, and starts a new count when the user asks again.
func TestTurnEndsAtTheToolCallLimit(t *testing.T) {
	a := fixture(t)
	a.toolCalls = a.Config.Execution.ToolCalls
	request := streamMsg{Final: true, Chunk: ollama.Response{Done: true, Message: session.Message{Role: "assistant", Content: "```wraith-run\n{\"command\":\"printf x\",\"reason\":\"test\"}\n```"}}}
	a.receive(request)
	if a.proposal == nil || strings.Contains(a.notice, "tool call limit") {
		t.Fatalf("manual mode, where every request is approved, has a limit: %q", a.notice)
	}

	a.proposal, a.popup, a.Config.Execution.Mode, a.Config.Execution.ToolCalls = nil, nil, "blocks", 0
	a.receive(request)
	if a.proposal == nil {
		t.Fatalf("a request was refused although the limit is off: %q", a.notice)
	}

	a.proposal, a.held, a.waits = nil, nil, ""
	a.dangerous, a.agentStopped, a.Config.Execution.Mode, a.Config.Execution.ToolCalls = true, false, "manual", 150
	a.receive(request)
	if a.proposal != nil || a.agentStopped || !strings.Contains(a.notice, "tool call limit") {
		t.Fatal("the request passed the limit, or the turn was stopped for good")
	}
	last := a.Session.Messages[len(a.Session.Messages)-1]
	if !last.Notice() || !strings.Contains(last.Content, "was not made: this turn has made its 150 tool calls") {
		t.Fatalf("the conversation does not say why the request went nowhere: %+v", last)
	}

	a.dangerous = false
	asked := 0
	a.Client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
		asked++
		reply, _ := json.Marshal(map[string]any{"done": true, "message": map[string]string{"role": "assistant", "content": "```wraith-run\n{\"command\":\"printf y\",\"reason\":\"test\"}\n```"}})
		return response(string(reply)), nil
	})
	a.runCommand("/retry")
	if a.agentStopped || a.toolCalls != 0 {
		t.Fatal("asking again did not give the turn a new allowance")
	}
	drain(t, a)
	if asked != 1 || a.proposal == nil || a.proposal.Command != "printf y" {
		t.Fatalf("the request made after asking again was dropped: calls=%d proposal=%+v notice=%q", asked, a.proposal, a.notice)
	}
}

// TestPromptOverAPendingRequestTellsTheModel records that the request was set aside, ahead of the new prompt.
func TestPromptOverAPendingRequestTellsTheModel(t *testing.T) {
	a := fixture(t)
	a.Client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
		return response(`{"done":true,"message":{"role":"assistant","content":"understood"}}`), nil
	})
	a.generation, a.agentStopped = session.ID(), false
	a.Session.Messages = []session.Message{{Role: "user", Content: "look around"}, {Role: "assistant", Content: "```wraith-run\n{\"command\":\"id\",\"reason\":\"test\"}\n```"}}
	a.proposal = &proposal{Command: "id", Reason: "test", Continue: true}
	a.Prompt.Set("do something else instead")
	a.submit()
	drain(t, a)

	if m := a.Session.Messages; len(m) != 5 || !m[2].Notice() || !strings.Contains(m[2].Content, "the last request was not run") || m[3].Content != "do something else instead" || m[4].Content != "understood" {
		t.Fatalf("the model is not told its request was set aside: %+v", a.Session.Messages)
	}
	if a.proposal != nil {
		t.Fatal("the set-aside request is still pending")
	}
}

// TestBackgroundApprovalReturnsReceiptAndDenialSparesItsJob stops the turn and the command it waits on at a
// denial, and leaves a job already in the background running until it is stopped by name.
func TestBackgroundApprovalReturnsReceiptAndDenialSparesItsJob(t *testing.T) {
	a := fixture(t)
	a.generation = session.ID()
	a.Client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
		var req ollama.Request
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
		}
		last := req.Messages[len(req.Messages)-1].Content
		if !strings.Contains(last, "background command accepted") || !strings.Contains(last, "id:") {
			t.Errorf("missing start receipt: %s", last)
		}

		return response(`{"done":true,"message":{"role":"assistant","content":"waiting for the result"}}`), nil
	})
	a.approve(proposal{Command: "sleep 30", Continue: true, Background: true})

	if !strings.Contains(a.popup.Title, "background") {
		t.Fatal("background launch not disclosed")
	}

	a.runApproved()

	if a.executing {
		t.Fatal("background job blocked chat")
	}

	drain(t, a)
	a.approve(proposal{Command: "sleep 31", Continue: true})
	a.runApproved()
	if len(a.awaited) != 1 {
		t.Fatalf("the turn does not wait on its second command: %v", a.awaited)
	}
	a.approve(proposal{Command: "printf declined", Continue: true})
	a.declineCommand()
	if !a.agentStopped || a.busy {
		t.Fatal("denial resumed the agent")
	}
	if last := a.Session.Messages[len(a.Session.Messages)-1]; !last.Notice() || last.Content != "the user declined the command printf declined; it was not executed." {
		t.Fatalf("the decline does not say what was declined: %q", last.Content)
	}
	deadline := time.Now().Add(5 * time.Second)
	for stopped := false; !stopped; {
		for _, job := range a.jobs.Snapshot() {
			switch r := job.Record; {
			case r.Command == "sleep 30" && !r.Finished.IsZero():
				t.Fatalf("a denial stopped a job already in the background: %+v", r)
			case r.Command == "sleep 31" && r.Status == "cancelled":
				stopped = r.StopCause == "decline"
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("the command the turn waited on outlived the denial")
		}
		time.Sleep(5 * time.Millisecond)
	}
	a.jobs.Close()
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
			a.receive(streamMsg{Final: true, Chunk: ollama.Response{Done: true, Message: session.Message{Role: "assistant", Content: content}}})

			if a.proposal != nil || a.pendingTool != nil || a.busy || a.toolCalls != 0 {
				t.Fatal("cancelled turn continued")
			}

			if n := len(a.Session.Messages); n > 0 && !a.Session.Messages[n-1].Interrupted {
				t.Fatal("cancelled response not marked interrupted")
			}
		})
	}
}

func TestOrdinaryApprovedRunFollowsExecutionMode(t *testing.T) {
	for _, mode := range []string{"manual", "blocks"} {
		t.Run(mode, func(t *testing.T) {
			a := fixture(t)
			a.Config.Execution.Mode = mode
			calls := 0
			a.Client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
				calls++
				return response(`{"done":true,"message":{"role":"assistant","content":"observed output"}}`), nil
			})
			a.approve(proposal{Command: "printf result", Source: "block"})
			a.runApproved()
			finishJobs(t, a)

			if mode == "manual" && (calls != 1 || len(a.Session.SharedRuns) != 1) {
				t.Fatal("agent mode did not observe ordinary run")
			}

			if mode == "blocks" && (calls != 0 || len(a.Session.Messages) != 0) {
				t.Fatal("blocks output shared automatically")
			}
		})
	}
}

func TestBarePrivateTargetRepairReachesResolvedApproval(t *testing.T) {
	a := fixture(t)
	a.environmentCommand("set TARGET_DOMAIN=private.example", false)
	a.popup = nil
	calls := 0
	a.Client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
		var req ollama.Request
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatal(err)
		}

		calls++

		for _, message := range req.Messages {
			if strings.Contains(message.Content, "private.example") {
				t.Error("private target reached provider")
			}
		}

		target := "TARGET_DOMAIN"
		if calls > 1 {
			if !strings.Contains(req.Messages[len(req.Messages)-1].Content, "bare private variable TARGET_DOMAIN") {
				t.Error("missing corrective feedback")
			}
			target = "wraith::TARGET_DOMAIN"
		}

		content := "```wraith-run\n{\"command\":\"printf %s " + target + "\",\"reason\":\"inspect configured target\"}\n```"
		data, _ := json.Marshal(ollama.Response{Done: true, Message: session.Message{Role: "assistant", Content: content}})
		return response(string(data)), nil
	})
	a.Prompt.Set("inspect the configured target")
	a.submit()
	drain(t, a)

	if calls != 2 || a.popup == nil || a.popup.Kind != "approval" || a.proposal == nil {
		t.Fatalf("corrected request lost approval: calls=%d notice=%s", calls, a.notice)
	}

	if a.proposal.Resolved != "printf %s private.example" || !strings.Contains(a.View(), "private.example") || !strings.Contains(a.View(), "inspect configured target") {
		t.Fatal("approval omitted resolved target or reason")
	}

	if len(a.jobs.Snapshot()) != 0 {
		t.Fatal("repair executed before approval")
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
	a.pendingTool = &contextual.ToolRequest{Tool: "extension", Name: "lookup", Arguments: []byte(`{}`)}
	a.cancelInput()
	if !a.agentStopped || a.pendingTool != nil {
		t.Fatal("a cancel over a pending tool call did not end the turn")
	}
}
