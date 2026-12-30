package ui

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/runner"
	"github.com/erdajt/wraith/internal/session"
)

func TestAgentRunLeavesDraftAndChatAvailable(t *testing.T) {
	a := jobbing(t)
	a.Prompt.Set("work on something else")
	receipt, calls := "", 0
	a.Client.HTTP.Transport = transport(func(req *http.Request) (*http.Response, error) {
		var body ollama.Request
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
			t.Error(err)
		}

		calls++
		last := body.Messages[len(body.Messages)-1].Content
		if calls == 1 {
			receipt = last
		}
		if calls == 2 && last != "work on something else" {
			t.Errorf("new prompt lost: %s", last)
		}

		return response(`{"done":true,"message":{"role":"assistant","content":"received"}}`), nil
	})
	id := startsJob(t, a, "apart")

	if a.popup != nil || a.Prompt.String() != "work on something else" {
		t.Fatal("background launch opened a dialog or replaced the draft")
	}

	saved, err := a.Store.Load(a.Session.ID)
	if err != nil || len(saved.Messages) != 1 || saved.Messages[0].Evidence == nil || saved.Messages[0].Evidence.ID != id {
		t.Fatalf("missing durable job receipt: %v", err)
	}
	drain(t, a)
	if calls != 1 || a.Prompt.String() != "work on something else" {
		t.Fatalf("the assistant did not continue beside the draft: calls=%d", calls)
	}
	if !strings.Contains(receipt, "background") || !strings.Contains(receipt, "id: "+id[:8]+"\n") {
		t.Fatalf("receipt did not reach the model beside the draft: %s", receipt)
	}

	a.submit()
	drain(t, a)
	if r, err := a.jobRecord(id); err != nil || !r.Background || !r.Finished.IsZero() {
		t.Fatalf("job stopped while chatting: %+v %v", r, err)
	}

	if calls != 2 || a.popup != nil {
		t.Fatalf("the running job blocked chat: calls=%d", calls)
	}
}

func finishJobs(t *testing.T, a *App) {
	t.Helper()
	deadline := time.After(3 * time.Second)
	polling := time.NewTicker(5 * time.Millisecond)
	defer polling.Stop()

	idle := func() bool { return !a.busy && len(a.jobs.Snapshot()) == 0 }
	for {
		if idle() {
			if a.Update(tick(time.Now())); idle() {
				return
			}
		}
		select {
		case now := <-polling.C:
			a.Update(tick(now))
		case msg := <-a.events:
			a.Update(msg)
		case <-deadline:
			t.Fatal("jobs did not finish")
		}
	}
}

// TestBackgroundReceiptRespectsInteractiveBarriers holds a call back only for what it would disturb.
// a draft and a shell pane are not among those: see TestModelCallStartsBesideLiveInput.
func TestBackgroundReceiptRespectsInteractiveBarriers(t *testing.T) {
	for _, barrier := range []string{"editor", "selection"} {
		t.Run(barrier, func(t *testing.T) {
			a := jobbing(t)
			startsJob(t, a, "work")
			a.editing = barrier == "editor"

			if barrier == "selection" {
				a.visualMode = "visual"
			}

			overdue(a)
			a.syncJobs()

			if a.busy || a.popup != nil {
				t.Fatal("background receipt interrupted an interactive action")
			}

			calls := 0
			a.Client.HTTP.Transport = transport(func(*http.Request) (*http.Response, error) {
				calls++
				return response(`{"done":true,"message":{"role":"assistant","content":"working independently"}}`), nil
			})
			a.editing, a.visualMode, a.focus = false, "", "prompt"
			a.syncJobs()
			drain(t, a)
			a.syncJobs()

			if calls != 1 || a.receiptSession != "" {
				t.Fatalf("deferred receipt lost or repeated: calls=%d", calls)
			}
		})
	}
}

func TestDeferredReceiptInvalidatesOrCoalesces(t *testing.T) {
	for _, action := range []string{"cancel", "session", "turn", "completion"} {
		t.Run(action, func(t *testing.T) {
			a := fixture(t)
			a.generation, a.agentStopped = session.ID(), false
			a.receiptSession, a.receiptGeneration = a.Session.ID, a.generation
			calls := 0
			a.Client.HTTP.Transport = transport(func(*http.Request) (*http.Response, error) {
				calls++
				return response(`{"done":true,"message":{"role":"assistant","content":"observed"}}`), nil
			})
			want := 0
			switch action {
			case "cancel":
				a.stopAgent("user")
			case "session":
				a.Session = session.New("other")
			case "turn":
				a.generation = session.ID()
			case "completion":
				r := runner.Record{ID: session.ID(), Session: a.Session.ID, Generation: a.generation, Agent: true, ShareOutput: true, Status: "completed", Finished: time.Now()}
				a.pendingRuns[r.ID] = r
				want = 1
			}

			a.deliver()
			drain(t, a)
			a.deliver()

			if calls != want || a.receiptSession != "" || len(a.Session.DeliveredRuns) != want {
				t.Fatalf("deferred receipt resumed incorrectly: calls=%d want=%d", calls, want)
			}
		})
	}
}
