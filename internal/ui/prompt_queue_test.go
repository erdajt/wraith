package ui

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/erdajt/wraith/internal/runner"
	"github.com/erdajt/wraith/internal/session"
)

// queue submits text while the conversation is taken and returns nothing, as a queued prompt starts no work.
func queue(t *testing.T, a *App, text string) {
	t.Helper()
	a.Prompt.Set(text)
	if cmd := a.submit(); cmd != nil {
		t.Fatalf("queueing %q started work", text)
	}
}

// users returns the content of every prompt the user sent, in order.
func users(s session.Session) []string {
	var out []string
	for _, m := range s.Messages {
		if m.Role == "user" && !m.Notice() {
			out = append(out, m.Content)
		}
	}
	return out
}

// TestPromptSubmittedWhileBusyIsQueuedAndSentOnce covers a prompt typed during a reply that asks for nothing.
func TestPromptSubmittedWhileBusyIsQueuedAndSentOnce(t *testing.T) {
	a := fixture(t)
	seen := requests(a)
	a.busy = true
	queue(t, a, "first thought")
	queue(t, a, "second thought")

	if len(a.queued) != 2 || a.Prompt.String() != "" || len(a.Session.Messages) != 0 || !strings.Contains(a.notice, "prompt queued") {
		t.Fatalf("prompt was not queued: %v %q", a.queued, a.notice)
	}
	if view := a.View(); !strings.Contains(view, "first thought") || !strings.Contains(view, "2 queued") {
		t.Fatal("queued prompts are not shown")
	}
	a.syncJobs()
	if len(*seen) != 0 || len(a.queued) != 2 {
		t.Fatal("queue was sent while the conversation was busy")
	}

	a.busy = false
	a.agentStopped, a.agentSteps, a.agentReads = true, 3, 2
	generation := a.generation
	a.syncJobs()
	drain(t, a)
	a.syncJobs()
	drain(t, a)

	if got := users(a.Session); len(got) != 2 || got[0] != "first thought" || got[1] != "second thought" {
		t.Fatalf("queued prompts stored as %v", got)
	}
	if len(*seen) != 1 || len(a.queued) != 0 || a.Session.Title != "first thought" {
		t.Fatalf("queue sent %d times, title %q", len(*seen), a.Session.Title)
	}
	if a.generation == generation || a.agentStopped || a.agentSteps != 0 || a.agentReads != 0 {
		t.Fatal("a queued prompt did not start a fresh turn")
	}
}

// TestQueuedPromptTravelsWithTheToolReply keeps the order the model needs: its tool's answer, then what the user said.
func TestQueuedPromptTravelsWithTheToolReply(t *testing.T) {
	a := pluginFixture(t, inlineTools)
	seen := requests(a)
	a.generation, a.agentStopped = session.ID(), false
	generation := a.generation
	a.busy = true
	queue(t, a, "use the other host")
	a.busy = false
	a.agentReads = 0

	calls(a, "hold", `{}`)
	a.Update(answer(a.call, "the answer"))
	a.syncJobs()
	drain(t, a)

	n := len(a.Session.Messages)
	if n < 3 || !strings.Contains(a.Session.Messages[n-3].Content, "the answer") || a.Session.Messages[n-2].Content != "use the other host" || a.Session.Messages[n-1].Role != "assistant" {
		t.Fatalf("tool reply and queued prompt are out of order: %+v", a.Session.Messages)
	}
	if len(*seen) != 1 || a.generation != generation || len(a.queued) != 0 {
		t.Fatalf("queued prompt did not join the running turn: %d calls", len(*seen))
	}
}

// TestQueuedPromptWaitsForAnOpenRequest answers the model's own request before the queue is sent.
func TestQueuedPromptWaitsForAnOpenRequest(t *testing.T) {
	a := fixture(t)
	seen := requests(a)
	a.generation, a.agentStopped = session.ID(), false
	a.busy = true
	queue(t, a, "and then stop")
	a.busy = false

	a.approve(proposal{Command: "id", Continue: true})
	if a.popup == nil || a.popup.Kind != "approval" {
		t.Fatal("approval did not open")
	}
	a.syncJobs()
	if len(*seen) != 0 || len(a.queued) != 1 || len(a.Session.Messages) != 0 {
		t.Fatal("queue was sent ahead of an open request")
	}

	a.declineCommand()
	a.popup = nil
	a.syncJobs()
	drain(t, a)
	n := len(a.Session.Messages)
	if len(*seen) != 1 || n != 3 || !strings.Contains(a.Session.Messages[0].Content, "declined") || a.Session.Messages[1].Content != "and then stop" {
		t.Fatalf("decline was not followed by the queued prompt: %+v", a.Session.Messages)
	}
}

// TestQueuedPromptSupersedesARequestThatCouldNotBeShown never strands the queue behind a request with no dialog.
func TestQueuedPromptSupersedesARequestThatCouldNotBeShown(t *testing.T) {
	a := fixture(t)
	seen := requests(a)
	a.busy = true
	queue(t, a, "never mind")
	a.busy = false
	a.proposal = &proposal{Command: "echo wraith::MISSING", Continue: true}
	a.syncJobs()
	drain(t, a)
	if len(*seen) != 1 || a.proposal != nil || len(a.queued) != 0 {
		t.Fatalf("queue stranded behind a request without a dialog: %d calls", len(*seen))
	}
}

// TestQueuedPromptFollowsNoticesAndReceipts fixes the order of everything a model call collects.
func TestQueuedPromptFollowsNoticesAndReceipts(t *testing.T) {
	a := fixture(t)
	seen := requests(a)
	finished := runner.Record{ID: session.ID(), Session: a.Session.ID, Agent: true, ShareOutput: true, Command: "make", Status: "completed", Output: "built\n", Finished: time.Now()}
	a.pendingRuns[finished.ID] = finished
	a.busy = true
	queue(t, a, "what failed?")
	a.busy = false
	a.syncJobs()
	drain(t, a)

	if n := len(a.Session.Messages); n != 3 || !a.Session.Messages[0].Notice() || a.Session.Messages[1].Content != "what failed?" || len(*seen) != 1 {
		t.Fatalf("notice and queued prompt out of order: %+v", a.Session.Messages)
	}
}

// TestCancelReturnsQueuedPromptsToTheDraft sends nothing and loses nothing.
func TestCancelReturnsQueuedPromptsToTheDraft(t *testing.T) {
	for _, command := range []bool{false, true} {
		a := fixture(t)
		seen := requests(a)
		a.busy = true
		queue(t, a, "one")
		queue(t, a, "two")
		a.Prompt.Set("three")
		if command {
			a.modelCommand("cancel", "")
		} else {
			a.cancelInput()
		}
		a.busy = false
		a.syncJobs()
		drain(t, a)

		if a.Prompt.String() != "one\n\ntwo\n\nthree" || len(a.queued) != 0 || len(*seen) != 0 || len(a.Session.Messages) != 0 {
			t.Fatalf("cancel lost or sent queued prompts: %q, %d calls", a.Prompt.String(), len(*seen))
		}
	}
}

// TestQueuedPromptHoldsTheConversationInPlace refuses to leave a conversation that still owes the user a send.
func TestQueuedPromptHoldsTheConversationInPlace(t *testing.T) {
	a := fixture(t)
	a.Session.Messages = []session.Message{{Role: "user", Content: "earlier"}, {Role: "assistant", Content: "reply"}}
	if err := a.Store.Save(a.Session); err != nil {
		t.Fatal(err)
	}
	id := a.Session.ID
	other := session.New(a.Config.Model)
	other.Directory, other.Provider = a.Directory, a.Config.Provider
	if err := a.Store.Save(other); err != nil {
		t.Fatal(err)
	}
	a.busy = true
	queue(t, a, "still to send")
	a.busy = false
	a.proposal = &proposal{Command: "id", Continue: true}

	a.sessionCommand("clear", "")
	a.resume(other.ID)
	a.confirmFork(0)
	if a.Session.ID != id || len(a.queued) != 1 || len(a.Session.Messages) != 2 {
		t.Fatalf("conversation changed under a queued prompt: %q", a.notice)
	}

	if cmd := a.quit(); cmd != nil || a.Prompt.String() != "still to send" || len(a.queued) != 0 || !strings.Contains(a.notice, "unsent draft") {
		t.Fatalf("quit discarded a queued prompt: %q %q", a.Prompt.String(), a.notice)
	}
}

// TestQueuedPromptSurvivesAFailedSave keeps the prompt queued and does not retry the save on every tick.
func TestQueuedPromptSurvivesAFailedSave(t *testing.T) {
	a := fixture(t)
	seen := requests(a)
	a.busy = true
	queue(t, a, "keep me")
	a.busy = false
	if err := a.Store.Save(a.Session); err != nil {
		t.Fatal(err)
	}
	a.syncJobs()
	result := a.listen()()
	restore := blockDraftSave(t, a, a.Session.ID)
	a.Update(result)
	if len(a.queued) != 1 || len(a.Session.Messages) != 0 || !strings.Contains(a.notice, "conversation save failed") {
		t.Fatalf("failed save lost the queued prompt: %q", a.notice)
	}

	a.notice = ""
	a.syncJobs()
	if a.notice != "" || a.historyWork != nil {
		t.Fatal("the failed save was retried at once")
	}

	restore()
	a.runCommand("retry")
	drain(t, a)
	if got := users(a.Session); len(got) != 1 || len(a.queued) != 0 || len(*seen) != 1 {
		t.Fatalf("queued prompt was not sent after the save recovered: %v", got)
	}
}

// TestSubmitSendsQueuedPromptsFirst keeps the order in which the user wrote, in one save and one call.
func TestSubmitSendsQueuedPromptsFirst(t *testing.T) {
	a := fixture(t)
	seen := requests(a)
	a.busy = true
	queue(t, a, "first")
	a.busy = false
	a.Prompt.Set("second")
	a.submit()
	drain(t, a)
	a.syncJobs()
	drain(t, a)

	if got := users(a.Session); len(got) != 2 || got[0] != "first" || got[1] != "second" || len(a.queued) != 0 || len(*seen) != 1 {
		t.Fatalf("a later prompt overtook the queue: %v, %d calls", got, len(*seen))
	}
}

// TestSubmitKeepsTheQueueWhenItsSaveFails loses neither the draft nor the queue.
func TestSubmitKeepsTheQueueWhenItsSaveFails(t *testing.T) {
	a := fixture(t)
	a.busy = true
	queue(t, a, "first")
	a.busy = false
	if err := a.Store.Save(a.Session); err != nil {
		t.Fatal(err)
	}
	a.Prompt.Set("second")
	result := a.submit()()
	restore := blockDraftSave(t, a, a.Session.ID)
	defer restore()
	a.Update(result)
	if len(a.queued) != 2 || a.queued[0] != "first" || a.queued[1] != "second" || a.Prompt.String() != "" || len(a.Session.Messages) != 0 || a.admission == nil || !a.admission.failed {
		t.Fatalf("failed save lost input: %v %q", a.queued, a.Prompt.String())
	}
}

// TestQueuedPromptReturnsToTheDraftWhenTheReplyFails sends nothing on top of an interrupted reply.
func TestQueuedPromptReturnsToTheDraftWhenTheReplyFails(t *testing.T) {
	a := fixture(t)
	seen := requests(a)
	a.busy = true
	a.streamSerial = 4
	queue(t, a, "follow up")
	a.receive(streamMsg{Serial: 4, Final: true, Err: errors.New("connection reset")})
	a.syncJobs()
	drain(t, a)
	if a.Prompt.String() != "follow up" || len(a.queued) != 0 || len(*seen) != 0 {
		t.Fatalf("a failed reply sent or lost the queued prompt: %q", a.Prompt.String())
	}
}

// TestQueuedPromptAsksBeforeOverflowingAndReturnsWhenDeclined checks room before anything is stored.
func TestQueuedPromptAsksBeforeOverflowingAndReturnsWhenDeclined(t *testing.T) {
	a := fixture(t)
	seen := requests(a)
	a.Config.Compact.Mode = "ask"
	a.busy = true
	queue(t, a, strings.Repeat("long prompt ", 40000))
	a.busy = false
	a.syncJobs()
	if a.popup == nil || a.popup.Kind != "overflow" || len(a.Session.Messages) != 0 || len(a.queued) != 1 {
		t.Fatalf("an overflowing queued prompt was stored without asking: %q", a.notice)
	}
	a.declineOverflow()
	a.popup = nil
	a.syncJobs()
	if len(a.queued) != 0 || !strings.HasPrefix(a.Prompt.String(), "long prompt") || len(*seen) != 0 || len(a.Session.Messages) != 0 {
		t.Fatal("declining compaction did not return the queued prompt to the draft")
	}
}

// TestQueuedPromptThatCannotBeSentStaysOwed stores the prompt and retries the call, never the save.
func TestQueuedPromptThatCannotBeSentStaysOwed(t *testing.T) {
	a := fixture(t)
	seen := requests(a)
	a.busy = true
	queue(t, a, "keep me")
	a.busy = false
	a.Config.Thinking = "unsupported level"
	a.syncJobs()
	drain(t, a)
	a.syncJobs()
	drain(t, a)

	if got := users(a.Session); len(got) != 1 || len(a.queued) != 0 || len(*seen) != 0 || a.receiptSession != a.Session.ID {
		t.Fatalf("an unsendable queued prompt was lost or duplicated: %v", got)
	}
	a.Config.Thinking = "auto"
	a.syncJobs()
	drain(t, a)
	if len(*seen) != 1 || len(users(a.Session)) != 1 {
		t.Fatalf("the owed call did not start once: %d calls", len(*seen))
	}
}
