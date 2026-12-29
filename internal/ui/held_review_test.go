package ui

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/runner"
	"github.com/erdajt/wraith/internal/session"
)

// quiet makes the last key old enough for a held question to open on the next tick.
func quiet(a *App) { a.lastKey = time.Now().Add(-2 * time.Second) }

// TestHeldApprovalLeavesCommandsAndKeysToTheUser keeps a request that has no dialog yet from acting like one.
func TestHeldApprovalLeavesCommandsAndKeysToTheUser(t *testing.T) {
	a := fixture(t)
	a.generation, a.agentStopped = session.ID(), false
	a.Prompt.Set("half a thought")
	asks(a, "id")
	if a.held == nil || a.proposal == nil || a.deciding() {
		t.Fatal("the request was not held")
	}
	for _, action := range []string{"command.pending", "prompt.send", "focus.next", "command.help"} {
		if !a.actionAllowed(action) {
			t.Fatalf("%s refused under a held request: %q", action, a.notice)
		}
	}
	if !a.inputAvailable() {
		t.Fatal("keys were refused under a held request")
	}

	a.submitCommand("/pending", commandInputPrompt)
	if a.popup == nil || a.popup.Kind != "approval" || a.popup.Index != 0 || !a.deciding() {
		t.Fatalf("/pending did not open the approval from the prompt: %q", a.notice)
	}
	if a.actionAllowed("prompt.send") {
		t.Fatal("an open approval did not hold back other actions")
	}
}

// TestApprovalNobodyOpenedStartsOnAChoiceThatRunsNothing guards against a key already on its way.
func TestApprovalNobodyOpenedStartsOnAChoiceThatRunsNothing(t *testing.T) {
	a := fixture(t)
	a.generation, a.agentStopped = session.ID(), false
	end := live(a, "draft")
	asks(a, "id")
	end()
	quiet(a)
	a.Update(tick(time.Now()))
	if a.popup == nil || a.popup.Kind != "approval" || a.popup.Items[a.popup.Index].Value != "view" || a.wary {
		t.Fatalf("an approval opened by the tick does not start on viewing: %+v", a.popup)
	}

	b := fixture(t)
	b.generation, b.agentStopped = session.ID(), false
	quiet(b)
	asks(b, "id")
	if b.popup == nil || b.popup.Index != 0 {
		t.Fatal("an approval opened at once did not start on its first choice")
	}

	c := fixture(t)
	c.generation, c.agentStopped = session.ID(), false
	c.held = &question{label: "compaction", open: func() tea.Cmd { return nil }}
	quiet(c)
	c.Update(tick(time.Now()))
	asks(c, "id")
	if c.popup == nil || c.popup.Index != 0 {
		t.Fatal("caution outlived the question it was meant for")
	}
}

// TestRequestThatCannotBeShownIsDropped leaves no request behind that nothing on screen can answer.
func TestRequestThatCannotBeShownIsDropped(t *testing.T) {
	a := fixture(t)
	a.generation, a.agentStopped = session.ID(), false
	quiet(a)
	asks(a, "echo wraith::MISSING")
	if a.proposal != nil || a.popup != nil || !strings.Contains(a.notice, "command cannot run") {
		t.Fatalf("an unshowable request was kept: %q", a.notice)
	}
	if !a.actionAllowed("prompt.send") {
		t.Fatal("an unshowable request still held back the user")
	}
}

// TestLaterReplyDoesNotReviveAnEarlierRequest ties a request to the reply that made it.
func TestLaterReplyDoesNotReviveAnEarlierRequest(t *testing.T) {
	a := fixture(t)
	a.generation, a.agentStopped = session.ID(), false
	quiet(a)
	a.proposal = &proposal{Command: "id", Source: "model", Continue: true}
	a.busy = true
	a.receive(streamMsg{Final: true, Chunk: ollama.Response{Done: true, Message: session.Message{Role: "assistant", Content: "nothing to run"}}})
	if a.proposal != nil || a.popup != nil || a.held != nil {
		t.Fatal("a reply without a request raised an earlier one")
	}
}

// TestSharingWaitsBehindAHeldQuestion starts no model call from the user's own share while a question waits.
func TestSharingWaitsBehindAHeldQuestion(t *testing.T) {
	a := fixture(t)
	seen := requests(a)
	a.generation, a.agentStopped = session.ID(), false
	a.Prompt.Set("half a thought")
	asks(a, "id")
	request := a.proposal
	a.Session.Messages = append(a.Session.Messages, session.Message{Role: "user", Content: "shared output"})

	a.continueEvidence()
	drain(t, a)
	if len(*seen) != 0 || a.held == nil || a.proposal != request || a.receiptSession != a.Session.ID {
		t.Fatalf("a share started a call over a held question: %d calls", len(*seen))
	}
}

// TestSubmitKeepsTheHeldRequestWhenItsSaveFails gives up nothing of the old turn for a prompt that was not sent.
func TestSubmitKeepsTheHeldRequestWhenItsSaveFails(t *testing.T) {
	a := fixture(t)
	a.generation, a.agentStopped = session.ID(), false
	a.Prompt.Set("half a thought")
	asks(a, "id")
	generation, request := a.generation, a.proposal
	if err := a.Store.Save(a.Session); err != nil {
		t.Fatal(err)
	}
	result := a.submit()()
	restore := blockDraftSave(t, a, a.Session.ID)
	defer restore()
	a.Update(result)
	if a.held == nil || a.proposal != request || a.generation != generation || a.Prompt.String() != "" || len(a.queued) != 1 || a.queued[0] != "half a thought" || a.admission == nil || !a.admission.failed {
		t.Fatalf("a failed save dropped the held request or accepted words: %q", a.notice)
	}
}

// TestHeldQueueQuestionDoesNotOutliveItsQueue asks nothing about prompts that went back to the draft.
func TestHeldQueueQuestionDoesNotOutliveItsQueue(t *testing.T) {
	a := fixture(t)
	a.Config.Compact.Mode = "ask"
	a.busy = true
	queue(t, a, strings.Repeat("long prompt ", 40000))
	a.busy = false
	a.lastKey = time.Now()
	a.syncJobs()
	if a.held == nil || a.popup != nil {
		t.Fatal("the overflow question was not held behind a recent key")
	}

	a.restoreQueued()
	a.Prompt.Set("")
	a.openHeld(true)
	if a.popup != nil || a.held != nil {
		t.Fatal("a question about an empty queue opened")
	}
}

// TestFailedNoticeSaveRestsTheLoop retries a save that failed after a pause, not on every tick.
func TestFailedNoticeSaveRestsTheLoop(t *testing.T) {
	a := fixture(t)
	record := runner.Record{ID: session.ID(), Session: a.Session.ID, Generation: a.generation, Command: "id", Status: "completed", Finished: time.Now()}
	a.pendingRuns[record.ID] = record
	root := a.Store.Root
	a.Store.Root = filepath.Join(t.TempDir(), "blocked")
	if err := os.WriteFile(a.Store.Root, []byte("blocked"), 0600); err != nil {
		t.Fatal(err)
	}
	a.advance()
	if !a.paused() || len(a.Session.DeliveredRuns) != 0 {
		t.Fatalf("a failed save did not rest the loop: %q", a.notice)
	}

	a.Store.Root = root
	a.advance()
	if len(a.Session.DeliveredRuns) != 0 {
		t.Fatal("the save was retried before the pause ended")
	}
	a.owedAfter = time.Time{}
	a.advance()
	if len(a.Session.DeliveredRuns) != 1 {
		t.Fatal("the notice was not stored once the pause ended")
	}
}

// TestQueueIsBounded keeps a repeating key from growing the queue without end.
func TestQueueIsBounded(t *testing.T) {
	a := fixture(t)
	a.busy = true
	for range maxQueued {
		a.Prompt.Set("again")
		a.submit()
	}
	a.Prompt.Set("one too many")
	a.submit()
	if len(a.queued) != maxQueued || a.Prompt.String() != "one too many" || !strings.Contains(a.notice, "already queued") {
		t.Fatalf("the queue grew past its bound: %d %q", len(a.queued), a.notice)
	}
}

// TestBudgetRollbackKeepsPromptsInTheOrderTheyWereWritten returns the rejected prompt ahead of those queued behind it.
func TestBudgetRollbackKeepsPromptsInTheOrderTheyWereWritten(t *testing.T) {
	a := fixture(t)
	a.Config.Compact.Mode = "ask"
	legacy := session.Message{Role: "user", Content: "retained command result", Evidence: &session.Evidence{ID: session.ID(), Kind: "result"}}
	a.Session.Messages = []session.Message{{Role: "user", Content: "written first"}, legacy}
	a.queued = []string{"written second"}
	a.recoverTransformedBudget(streamMsg{Err: errors.New("context is full"), Submission: &chatSubmission{Session: a.Session.ID, Messages: a.Session.Clone().Messages, Draft: "written first"}})
	if a.Prompt.String() != "written first\n\nwritten second" || len(a.queued) != 0 || a.pendingPrompt != a.Prompt.String() || len(a.Session.Messages) != 1 || !a.Session.Messages[0].Notice() {
		t.Fatalf("rollback reordered or lost prompts: %q %v", a.Prompt.String(), a.queued)
	}
	saved, err := a.Store.Load(a.Session.ID)
	if err != nil || saved.Draft != a.Prompt.String() || len(saved.Messages) != 1 || saved.Messages[0].Evidence == nil || saved.Messages[0].Evidence.ID != legacy.Evidence.ID {
		t.Fatalf("rollback did not persist the complete draft: %q, %v", saved.Draft, err)
	}
}

// TestCursorOnAQueuedPromptStaysWithIt gives every queued row its own place and follows a sent prompt to the end.
func TestCursorOnAQueuedPromptStaysWithIt(t *testing.T) {
	a := fixture(t)
	a.Session.Messages = []session.Message{{Role: "user", Content: "question"}, {Role: "assistant", Content: "answer\nwith lines"}}
	a.queued = []string{"first queued", "second queued"}
	a.follow = false
	lines := a.transcript(60)
	for i, row := range lines {
		if strings.Contains(row.Text, "first queued") {
			a.chatCursor, a.chatColumn = i, 2
		}
	}
	a.transcript(34)
	if !strings.Contains(a.rows[a.chatCursor].Text, "first queued") {
		t.Fatalf("the cursor left its queued prompt on reflow: %q", a.rows[a.chatCursor].Text)
	}

	a.Session.Messages = append(a.Session.Messages, session.Message{Role: "user", Content: "first queued"}, session.Message{Role: "user", Content: "second queued"})
	a.queued = nil
	a.transcript(34)
	if a.chatCursor != len(a.rows)-1 {
		t.Fatalf("the cursor did not follow the sent prompt to the end: row %d of %d", a.chatCursor, len(a.rows))
	}
}

// TestPendingSaysWhyItCannotOpenYet answers the command even when the question has to wait.
func TestPendingSaysWhyItCannotOpenYet(t *testing.T) {
	a := fixture(t)
	a.held = &question{label: "command approval", open: func() tea.Cmd { return nil }}
	a.popup = &menu{Kind: "settings", Title: "settings"}
	a.runCommand("pending")
	if a.held == nil || !strings.Contains(a.notice, "opens after the current dialog") {
		t.Fatalf("/pending stayed silent: %q", a.notice)
	}
	a.popup = nil
	a.lastKey = time.Now()
	a.Update(tea.WindowSizeMsg{Width: 160, Height: 40})
	if view := a.View(); !strings.Contains(view, "command approval waiting") || !strings.Contains(view, "opens after the current dialog") {
		t.Fatal("the status line hides what was just said behind the waiting question")
	}
}

// TestPendingMotionsAndLoadingCountAsLiveInput extends what a dialog must not open over.
func TestPendingMotionsAndLoadingCountAsLiveInput(t *testing.T) {
	for name, set := range map[string]func(*App){
		"count":   func(a *App) { a.chatCount = "3" },
		"g":       func(a *App) { a.chatG = true },
		"z":       func(a *App) { a.chatZ = true },
		"motion":  func(a *App) { a.chatMotionPending = "f" },
		"loading": func(a *App) { a.loading = true },
	} {
		t.Run(name, func(t *testing.T) {
			a := fixture(t)
			quiet(a)
			if a.inputLive() {
				t.Fatal("idle input reads as live")
			}
			set(a)
			if !a.inputLive() {
				t.Fatal("pending input does not read as live")
			}
		})
	}
}

// TestBackgroundQuestionIsHeldEvenWhenInputIsFree never opens a dialog for a conversation the user cannot see.
func TestBackgroundQuestionIsHeldEvenWhenInputIsFree(t *testing.T) {
	a := fixture(t)
	quiet(a)
	other := &conversation{Session: session.New(a.Session.Model)}
	a.background = map[string]*conversation{other.Session.ID: other}
	opened := false
	a.within(other, func() tea.Cmd {
		return a.raise(&question{label: "command approval", open: func() tea.Cmd { opened = true; return nil }})
	})
	if opened || other.held == nil || a.held != nil || a.popup != nil {
		t.Fatal("a background question opened by itself")
	}
}

// TestScreenStateHoldsBackOnlyTheConversationOnScreen leaves a background conversation free of the user's selection and view.
func TestScreenStateHoldsBackOnlyTheConversationOnScreen(t *testing.T) {
	a := fixture(t)
	requests(a)
	other := &conversation{Session: session.New(a.Session.Model), Client: a.Client, Info: a.Info, generation: session.ID()}
	other.Session.Messages = []session.Message{{Role: "user", Content: "work"}}
	a.background = map[string]*conversation{other.Session.ID: other}
	a.visualMode, a.follow = "visual", false
	if a.canAppend() {
		t.Fatal("a selection did not hold back the conversation on screen")
	}
	for name, set := range map[string]func(bool){"model load": func(on bool) { a.loading = on }, "editor": func(on bool) { a.editing = on }} {
		a.visualMode = ""
		set(true)
		held, free := !a.canAppend(), false
		a.within(other, func() tea.Cmd { free = a.canAppend(); return nil })
		set(false)
		if !held || !free {
			t.Fatalf("%s: held on screen %t, free in the background %t", name, held, free)
		}
	}
	a.visualMode, a.loading = "visual", true
	free := false
	a.within(other, func() tea.Cmd {
		free = a.canAppend()
		return a.startChat()
	})
	if !free || !other.busy {
		t.Fatal("the user's selection held back a background conversation")
	}
	if a.follow {
		t.Fatal("a background request moved the view on screen")
	}
	pump(t, a, "the background reply", func() bool { return !other.busy })
	if _, _, err := a.startConversation(conversationSpec{Prompt: "go"}, nil); err == nil {
		t.Fatal("a conversation was started before the model was known")
	}
}

// TestPolicyResultReachesTheConversationThatAsked routes a policy decision by its owner.
func TestPolicyResultReachesTheConversationThatAsked(t *testing.T) {
	a := fixture(t)
	other := &conversation{Session: session.New(a.Session.Model), generation: session.ID(), policySerial: 1}
	a.background = map[string]*conversation{other.Session.ID: other}
	request := proposal{Command: "id", launch: runner.Record{ID: session.ID(), Session: other.Session.ID, Generation: other.generation}}
	other.proposal = &request
	other.popup = &menu{Kind: "command-policy"}
	mine := &proposal{Command: "whoami", launch: runner.Record{ID: session.ID(), Session: a.Session.ID, Generation: a.generation}}
	a.proposal, a.policySerial, a.notice = mine, 1, "notice on screen"

	hooks, _ := json.Marshal(a.pluginManifest.Hooks)
	a.Update(commandPolicyMsg{owner: other, Runtime: a.plugins, Serial: 1, Hooks: sha256.Sum256(hooks), Proposal: request, Result: plugin.HookResult{Decision: "deny", Reason: "not here"}})
	if other.proposal != nil || other.popup != nil || !strings.Contains(other.notice, "not here") {
		t.Fatalf("the decision did not reach its conversation: %q", other.notice)
	}
	if a.proposal != mine || a.notice != "notice on screen" {
		t.Fatal("another conversation's decision changed the one on screen")
	}
}
