package ui

import (
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/runner"
	"github.com/erdajt/wraith/internal/session"
)

// endedRun keeps a finished command for a conversation, with the diff of a file it wrote.
func endedRun(a *App, owner, output string, started time.Time) string {
	r := runner.Record{ID: session.ID(), Session: owner, Agent: true, ShareOutput: true, Output: output, Status: "completed", Started: started, Finished: time.Now()}
	a.pendingRuns[r.ID], a.wrote[r.ID] = r, []fileWrite{{path: "notes.txt"}}
	return r.ID
}

// TestResultsAreToldInTheOrderTheyStarted does not depend on which one ended first.
func TestResultsAreToldInTheOrderTheyStarted(t *testing.T) {
	a := fixture(t)
	now := time.Now()
	last := endedRun(a, a.Session.ID, "last", now)
	first := endedRun(a, a.Session.ID, "first", now.Add(-time.Hour))
	middle := endedRun(a, a.Session.ID, "middle", now.Add(-time.Minute))
	a.deliver()
	if !slices.Equal(a.Session.DeliveredRuns, []string{first, middle, last}) {
		t.Fatalf("told in another order: %+v", a.Session.Messages)
	}
	if len(a.pendingRuns)+len(a.wrote) != 0 {
		t.Fatal("what was told is still kept")
	}
}

// TestLookingAtWhatIsDueChangesNothing keeps results a request was only measured with, those told already included.
func TestLookingAtWhatIsDueChangesNothing(t *testing.T) {
	a := fixture(t)
	told := endedRun(a, a.Session.ID, "told", time.Now())
	endedRun(a, a.Session.ID, "new", time.Now())
	a.recoveredRuns[told] = true
	a.Session.DeliveredRuns = []string{told}
	if candidate, _, _ := a.undelivered(); len(candidate.DeliveredRuns) != 2 {
		t.Fatalf("the new result is missing: %+v", candidate.Messages)
	}
	if len(a.pendingRuns) != 2 || len(a.wrote) != 2 || len(a.recoveredRuns) != 1 || len(a.Session.DeliveredRuns) != 1 {
		t.Fatal("looking dropped or told a result")
	}
}

// TestAToldResultIsForgottenEvenWhenItIsNotReady does not wait for file history that nobody needs any more.
func TestAToldResultIsForgottenEvenWhenItIsNotReady(t *testing.T) {
	a := fixture(t)
	id := endedRun(a, a.Session.ID, "told", time.Now())
	a.recoveredRuns[id], a.Session.DeliveredRuns = true, []string{id}
	if a.recoveredRunReady(id) {
		t.Fatal("the result is ready")
	}
	a.storeDeliveries()
	if len(a.pendingRuns)+len(a.wrote)+len(a.recoveredRuns) != 0 || len(a.Session.Messages) != 0 {
		t.Fatal("the result is still kept or was told again")
	}
}

// TestSharingAResultForgetsAllOfIt includes the diffs of the files the command wrote.
func TestSharingAResultForgetsAllOfIt(t *testing.T) {
	a := fixture(t)
	requests(a)
	id := endedRun(a, a.Session.ID, "evidence", time.Now())
	a.publishSharedRun(a.pendingRuns[id])
	drain(t, a)
	if len(a.pendingRuns)+len(a.wrote) != 0 || !slices.Contains(a.Session.SharedRuns, id) {
		t.Fatalf("kept after sharing: %d results, %d diffs", len(a.pendingRuns), len(a.wrote))
	}
}

// TestAConversationEndsAfterItsPromptToldAResult reports once, with the result in the request of the prompt.
func TestAConversationEndsAfterItsPromptToldAResult(t *testing.T) {
	a := fixture(t)
	seen := replies(a, func(string) string { return "done" })
	c := begin(t, a, conversationSpec{Prompt: "look"})
	id := endedRun(a, c.Session.ID, "evidence", time.Now())
	report := ended(t, a, c)
	if report.Reason != "replied" || !slices.Contains(c.Session.DeliveredRuns, id) || len(*seen) != 1 || !strings.Contains((*seen)[0], "evidence") {
		t.Fatalf("%+v after %d requests", report, len(*seen))
	}
}

// TestAStoppedTurnKeepsItsCount does not get new calls from a command that ends after the stop, as a turn does that
// goes on with it.
func TestAStoppedTurnKeepsItsCount(t *testing.T) {
	for _, stopped := range []bool{true, false} {
		a := fixture(t)
		id := endedRun(a, a.Session.ID, "evidence", time.Now())
		r := a.pendingRuns[id]
		r.Notify = true
		a.pendingRuns[id] = r
		a.agentStopped, a.toolCalls, a.refused = stopped, 5, 3
		a.storeDeliveries()
		if kept := a.toolCalls == 5 && a.refused == 3; kept != stopped || a.toolCalls+a.refused != 0 && !kept || !slices.Equal(a.Session.DeliveredRuns, []string{id}) {
			t.Fatalf("stopped %t: %d calls and %d refusals counted, told %v", stopped, a.toolCalls, a.refused, a.Session.DeliveredRuns)
		}
	}
}

// TestAConversationWaitsForAResultThatIsNotReady does not report before it was told everything, also when it is
// stopped.
func TestAConversationWaitsForAResultThatIsNotReady(t *testing.T) {
	for _, waiting := range []bool{true, false} {
		a := fixture(t)
		c := &conversation{Session: session.New(a.Session.Model), generation: session.ID()}
		c.Session.Messages = []session.Message{{Role: "assistant", Content: "done"}}
		a.background = map[string]*conversation{c.Session.ID: c}
		if waiting {
			a.recoveredRuns[endedRun(a, c.Session.ID, "evidence", time.Now())] = true
		}
		a.within(c, a.settle)
		rests := false
		a.within(c, func() tea.Cmd { _, rests = a.resting(); return nil })
		if c.ended == waiting || rests == waiting {
			t.Fatalf("waiting %t: ended %t, rests %t", waiting, c.ended, rests)
		}
		if !waiting {
			continue
		}
		a.stopConversation(c, "stopped")
		a.within(c, a.settle)
		if c.ended {
			t.Fatal("the stopped conversation ended before it was told")
		}
	}
}
