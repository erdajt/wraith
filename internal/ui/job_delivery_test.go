package ui

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/runner"
	"github.com/erdajt/wraith/internal/session"
)

// TestCompletionJoinsBesideDraftAndCallsTheModel stores a result while a draft is open and calls the model once.
// the draft is untouched, and a result never reaches another conversation.
func TestCompletionJoinsBesideDraftAndCallsTheModel(t *testing.T) {
	a := fixture(t)
	seen := requests(a)
	a.generation, a.agentStopped = session.ID(), false
	r := runner.Record{ID: session.ID(), Session: a.Session.ID, Generation: a.generation, Agent: true, ShareOutput: true, Output: "evidence", Status: "completed", Finished: time.Now()}
	a.pendingRuns[r.ID] = r

	original := a.Session
	a.Session = session.New("other")
	a.deliver()
	if len(a.Session.Messages) != 0 {
		t.Fatal("output crossed session boundary")
	}
	a.Session = original

	a.Prompt.Set("unsent draft")
	draft := *a.Prompt
	a.deliver()
	if saved, err := a.Store.Load(original.ID); err != nil || len(saved.DeliveredRuns) != 1 || len(saved.Messages) != 1 {
		t.Fatal("delivery not durable before the call")
	}
	drain(t, a)
	a.pendingRuns[r.ID] = r
	a.deliver()
	drain(t, a)

	if !reflect.DeepEqual(*a.Prompt, draft) || a.popup != nil {
		t.Fatal("completion disturbed the draft")
	}
	if len(a.Session.DeliveredRuns) != 1 || len(*seen) != 1 || !strings.Contains((*seen)[0], "evidence") {
		t.Fatalf("result was not delivered once beside the draft: %d calls", len(*seen))
	}
}

func TestStoppedTurnStoresItsResultWithoutAModelCall(t *testing.T) {
	a := fixture(t)
	seen := requests(a)
	a.agentStopped = true
	r := runner.Record{ID: session.ID(), Session: a.Session.ID, Agent: true, ShareOutput: true, Output: "evidence", Finished: time.Now()}
	a.pendingRuns[r.ID] = r
	a.deliver()
	a.pendingRuns[r.ID] = r
	a.deliver()
	drain(t, a)

	if len(a.Session.Messages) != 1 || len(a.Session.DeliveredRuns) != 1 || a.busy || len(*seen) != 0 {
		t.Fatal("duplicate evidence or stopped turn resumed")
	}
}

func TestCompletionDoesNotInterruptEditorOrSelection(t *testing.T) {
	a := fixture(t)
	r := runner.Record{ID: session.ID(), Session: a.Session.ID, Agent: true, Finished: time.Now()}
	a.pendingRuns[r.ID] = r
	a.editing = true
	a.deliver()
	a.editing = false
	a.showRun(r, "text")
	a.popup.Reader.Frozen = true
	a.deliver()

	if len(a.Session.Messages) != 0 || len(a.pendingRuns) != 1 {
		t.Fatal("interactive barrier ignored")
	}
}

func TestHiddenResultDisclosesStatusWithoutOutputOrError(t *testing.T) {
	a := fixture(t)
	a.agentStopped = true
	r := runner.Record{ID: session.ID(), Session: a.Session.ID, Agent: true, ShareOutput: true, OutputHidden: true, Command: "printf result", Status: "failed", Error: "private-error", Output: "private-output", Finished: time.Now()}
	a.pendingRuns[r.ID] = r
	a.deliver()
	got := a.Session.Messages[0].Content
	if strings.Contains(got, "private-") || !strings.Contains(got, "output withheld") || len(a.Session.SharedRuns) != 0 {
		t.Fatalf("hidden result: %s", got)
	}
}

func TestPendingResultIsIncludedWithNextSubmittedDraft(t *testing.T) {
	a := fixture(t)
	r := runner.Record{ID: session.ID(), Session: a.Session.ID, Agent: true, ShareOutput: true, Output: "queued evidence", Finished: time.Now()}
	a.pendingRuns[r.ID] = r
	a.Client.HTTP.Transport = transport(func(req *http.Request) (*http.Response, error) {
		var body ollama.Request
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		n := len(body.Messages)
		if n < 3 || !strings.Contains(body.Messages[n-2].Content, "queued evidence") || body.Messages[n-1].Content != "use the result" {
			t.Errorf("pending result not delivered with draft: %+v", body.Messages)
		}

		return response(`{"done":true,"message":{"role":"assistant","content":"done"}}`), nil
	})
	a.Prompt.Set("use the result")
	a.submit()
	admitted(t, a, a.conversation)
	if len(a.pendingRuns) != 0 {
		t.Fatal("the result is kept after the prompt that told it was saved")
	}
	drain(t, a)

	if len(a.Session.DeliveredRuns) != 1 || len(a.Session.Messages) != 3 {
		t.Fatalf("the result was not told once: %+v", a.Session.Messages)
	}
}

func TestReconciliationPersistsEvidenceWithoutRestartingAgent(t *testing.T) {
	a := fixture(t)
	seen := modelCalls(a, func(string) string { return "unexpected" })
	r := runner.Record{ID: session.ID(), Session: a.Session.ID, Agent: true, ShareOutput: true, Output: "completed offline", Finished: time.Now()}

	if err := a.history().Save(r); err != nil {
		t.Fatal(err)
	}

	a.reconcileJobs()

	a.deliver()
	drain(t, a)
	if a.busy || !a.agentStopped || len(seen) != 0 {
		t.Fatal("reconciliation restarted agent")
	}

	a.reconcileJobs()
	a.deliver()

	if len(a.Session.Messages) != 1 || !strings.Contains(a.Session.Messages[0].Content, "completed offline") {
		t.Fatal("reconciliation lost or duplicated output")
	}
	saved, err := a.Store.Load(a.Session.ID)
	if err != nil || len(saved.DeliveredRuns) != 1 || saved.DeliveredRuns[0] != r.ID || len(seen) != 0 {
		t.Fatalf("reconciliation did not persist exactly one stopped-agent result: %v", err)
	}
}

func TestCommandEvidenceKeepsTrustedIdAcrossProviderDispatch(t *testing.T) {
	a := fixture(t)
	a.environmentCommand("set TOKEN=ab", false)
	a.environmentCommand("set FIELD=line", false)
	a.popup = nil
	r := runner.Record{ID: strings.Repeat("ab", 12), Session: a.Session.ID, ShareOutput: true, Agent: true, Output: "ab line\n", Finished: time.Now()}
	a.pendingRuns[r.ID] = r
	a.agentStopped = false
	a.Client.HTTP.Transport = transport(func(req *http.Request) (*http.Response, error) {
		var body ollama.Request
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		text := body.Messages[len(body.Messages)-1].Content
		if !strings.Contains(text, "id: "+r.ID[:8]+"\n") || strings.Contains(text, "ab line") || !strings.Contains(text, "wraith::TOKEN wraith::FIELD") {
			t.Errorf("evidence corrupted: %s", text)
		}

		return response(`{"done":true,"message":{"role":"assistant","content":"done"}}`), nil
	})
	a.deliver()
	drain(t, a)

	if a.Session.Messages[0].Evidence == nil {
		t.Fatal("evidence metadata missing")
	}
}

func TestStoppedJobNoticeNamesItsCauseWithoutAModelCall(t *testing.T) {
	for _, receipted := range []bool{false, true} {
		a := fixture(t)
		seen := requests(a)
		a.generation, a.agentStopped = session.ID(), false
		r := runner.Record{ID: session.ID(), Session: a.Session.ID, Generation: a.generation, Agent: true, ShareOutput: true, Command: "sleep 30", Status: "cancelled", StopCause: "user", ExitCode: -1, Finished: time.Now()}
		if receipted {
			a.Session.Messages = append(a.Session.Messages, a.receipt(r))
		}
		a.pendingRuns[r.ID] = r
		a.deliver()
		drain(t, a)

		last := a.Session.Messages[len(a.Session.Messages)-1]
		if !last.Notice() || !strings.Contains(last.Content, "status: cancelled (stopped by the user)") || len(*seen) != 0 {
			t.Fatalf("receipted=%t: stopped job notice or wake is wrong: %q, %d calls", receipted, last.Content, len(*seen))
		}
	}
}

func TestCancelAndQuitRecordTheirOwnStopCause(t *testing.T) {
	for _, cause := range []string{"user", "quit"} {
		a := fixture(t)
		a.approve(proposal{Command: "sleep 30", Continue: true})
		a.runApproved()
		if cause == "user" {
			a.stopAgent("user")
		}
		a.Close()

		records, err := a.history().List()
		if err != nil || len(records) != 1 || records[0].Status != "cancelled" || records[0].StopCause != cause {
			t.Fatalf("%s stop was recorded as %+v, %v", cause, records, err)
		}
	}
}

// unsavable runs a job of the given conversation whose final record cannot be written, and returns its id.
func unsavable(t *testing.T, a *App, owner string) string {
	t.Helper()
	release := make(chan struct{})
	record := runner.Record{ID: session.ID(), Session: owner, Command: "probe", Source: "extension", Agent: true, ShareOutput: true}
	err := a.jobs.StartTask(t.Context(), record, time.Minute, func(ctx context.Context, output io.Writer) error {
		<-release
		_, err := io.WriteString(output, "evidence")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}

	saved := filepath.Join(a.Paths.Data, "commands", record.ID+".json.gz")
	if err := os.Remove(saved); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(saved, "held"), 0o700); err != nil {
		t.Fatal(err)
	}

	close(release)
	return record.ID
}

// TestResultIsDeliveredOnceWhenItsRecordCannotBeSaved keeps the result of a command whose history write failed.
func TestResultIsDeliveredOnceWhenItsRecordCannotBeSaved(t *testing.T) {
	a := fixture(t)
	id := unsavable(t, a, a.Session.ID)

	requests(a)
	reported := false
	pump(t, a, "the result", func() bool {
		reported = reported || strings.Contains(a.notice, "command history: ")
		return slices.Contains(a.Session.DeliveredRuns, id)
	})
	if !reported || len(a.Session.Messages) == 0 || !strings.Contains(a.Session.Messages[0].Content, "evidence") {
		t.Fatalf("the result or the failed save was lost: %v %+v", reported, a.Session.Messages)
	}
	select {
	case a.jobs.Updates <- struct{}{}:
	default:
	}
	if a.drainJobs(); len(a.pendingRuns) != 0 {
		t.Fatal("the result was offered a second time")
	}
}

// TestConversationEndsWhenItsCommandCannotBeSaved does not wait for a job the manager keeps after a failed save.
func TestConversationEndsWhenItsCommandCannotBeSaved(t *testing.T) {
	a := fixture(t)
	replies(a, func(string) string { return "done" })
	c := begin(t, a, conversationSpec{Prompt: "look", Label: "scout"})
	id := unsavable(t, a, c.Session.ID)

	if report := ended(t, a, c); !slices.Contains(c.Session.DeliveredRuns, id) {
		t.Fatalf("the conversation ended without its result: %+v", report)
	}
}
