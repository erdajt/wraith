package ui

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/variables"
)

// failCompaction ends a compaction of the conversation without a result.
func failCompaction(a *App) {
	a.busy, a.compacting = true, true
	a.Update(workMsg{compactMsg{a.conversation, session.Session{}, "", errors.New("no memory")}})
}

// TestFailedCompactionTakesTheQuestionOfItsCallAlong leaves no question about a file without the call that asked it.
func TestFailedCompactionTakesTheQuestionOfItsCallAlong(t *testing.T) {
	a, _ := readable(t, "blocks")
	runWorkspace(t, a, peek(a, true), func(ctx context.Context, loop func(func() tea.Cmd)) error {
		return settled(ctx, loop, func() bool { return a.quiet() })
	})
	before := len(a.Session.Messages)
	failCompaction(a)
	if a.held != nil || a.taken() != nil || !a.agentStopped || !a.canContinue() {
		t.Fatalf("the question outlived its call: held=%v call=%v", a.held != nil, a.taken() != nil)
	}
	for _, m := range a.Session.Messages[before:] {
		if strings.Contains(m.Content, "no room for it") {
			t.Fatalf("a file that was never given is told as a reply that was lost: %q", m.Content)
		}
	}
}

// TestFailedCompactionTellsOfAFileThatWasChanged says to read a file again when the reply about its change is lost.
func TestFailedCompactionTellsOfAFileThatWasChanged(t *testing.T) {
	a, _ := changing(t, "manual")
	runWorkspace(t, a, put(a, "notes.txt", "after"), func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := offeredChange(ctx, loop, a); err != nil {
			return err
		}
		loop(func() tea.Cmd { a.visualMode = "v"; return a.changeAction("apply") })
		return settled(ctx, loop, func() bool {
			return a.historyWork == nil && a.made() != nil && a.made().result != nil && a.made().result.change.settled
		})
	})
	failCompaction(a)
	last := a.Session.Messages[len(a.Session.Messages)-1]
	if a.taken() != nil || !a.agentStopped || !strings.Contains(last.Content, "read the file before changing it again") {
		t.Fatalf("the change was not told: %q", last.Content)
	}
}

// TestNoAnswerStartsWhileACallIsOut keeps the reply of a call the user shared something beside.
func TestNoAnswerStartsWhileACallIsOut(t *testing.T) {
	a := held(t)
	requests(a)
	call := a.made()
	a.Session.Share(session.Message{Role: "notice", Content: "terminal snapshot"})
	a.continueEvidence()
	if shared := a.Session.Messages[len(a.Session.Messages)-1]; a.busy || a.made() != call || shared.Call != nil {
		t.Fatalf("the model was called before the call had its reply, or %+v was taken for it", shared)
	}
	a.Update(answer(call, "the answer"))
	drain(t, a)
	if found := answers(a); len(found) != 1 || found[0].Evidence.Output != "the answer" || found[0].Call == nil || found[0].Call.ID != call.request.ID {
		t.Fatalf("the reply was lost: %+v", found)
	}
}

// TestClearClosesTheQuestionOfTheConversationBefore does not leave a dialog about a file of another conversation.
func TestClearClosesTheQuestionOfTheConversationBefore(t *testing.T) {
	a, _ := changing(t, "manual")
	runWorkspace(t, a, put(a, "notes.txt", "after"), func(ctx context.Context, loop func(func() tea.Cmd)) error {
		return offeredChange(ctx, loop, a)
	})
	a.sessionCommand("clear", "")
	if a.popup != nil || a.held != nil || a.taken() != nil || len(a.Session.Messages) != 0 {
		t.Fatalf("the question is still open: popup=%v held=%v", a.popup != nil, a.held != nil)
	}
}

// TestACallIsKeptBesideItsTextAndItsResultNamesIt saves what a model wrote as a block as a call, with its private
// value as a reference, and ties the reply to it.
func TestACallIsKeptBesideItsTextAndItsResultNamesIt(t *testing.T) {
	a := pluginFixture(t, inlineTools)
	a.environmentCommand("set TARGET=private.example", false)
	a.popup = nil
	seen := modelCalls(a, func(string) string { return "noted" })
	a.generation, a.agentStopped = session.ID(), false
	first := calls(a, "lookup", `{"key":"private.example"}`)
	runWorkspace(t, a, first, func(ctx context.Context, _ func(func() tea.Cmd)) error {
		return sent(ctx, seen, "value of wraith::TARGET")
	})

	saved, err := a.Store.Load(a.Session.ID)
	if err != nil || len(saved.Messages) < 2 {
		t.Fatalf("the conversation was not saved: %v", err)
	}
	asked, answered := saved.Messages[0], saved.Messages[1]
	if asked.Call == nil || !strings.HasPrefix(asked.Call.ID, "call_") || asked.Call.Name != "lookup" || string(asked.Call.Arguments) != `{"key":"wraith::TARGET"}` || strings.Contains(asked.Content, "wraith-tool") {
		t.Fatalf("the call was not kept beside its text: %+v", asked)
	}
	if answered.Call == nil || answered.Call.ID != asked.Call.ID || len(answered.Call.Arguments) != 0 || answered.Evidence == nil {
		t.Fatalf("the reply does not name its call: %+v", answered)
	}
	if shown := display(saved.Messages, 0); strings.Contains(shown, "lookup") {
		t.Fatalf("an answered call is shown twice: %q", shown)
	}
}

// TestRejectedRequestLeavesNoEarlierOne ends the request of the answer before when the next one cannot be read.
func TestRejectedRequestLeavesNoEarlierOne(t *testing.T) {
	a := fixture(t)
	requests(a)
	a.agentStopped, a.busy = false, true
	a.proposal = &proposal{Command: "stale", Continue: true}
	a.receive(streamMsg{Serial: a.streamSerial, Final: true, Chunk: ollama.Response{Done: true, Message: session.Message{Role: "assistant", Content: "```wraith-tool\n{\"tool\":\"extension\",\"name\":\n```"}}})
	if a.proposal != nil || !strings.HasPrefix(a.notice, "request rejected") {
		t.Fatalf("an earlier request is still offered: %q", a.notice)
	}
}

// TestACallThatCannotBeHiddenStopsTheAnswer tells the user when a private value stands where it cannot be replaced,
// saves none of it, and makes none of the calls after it.
func TestACallThatCannotBeHiddenStopsTheAnswer(t *testing.T) {
	a := fixture(t)
	a.Variables = variables.NewSnapshot([]variables.Entry{{Name: "TARGET", Value: "private.example"}}, nil)
	calls := []session.Call{{Name: "lookup", Arguments: json.RawMessage(`{"private.example":"v"}`)}, {Name: "lookup", Arguments: json.RawMessage(`{"key":"b"}`)}}
	a.receive(streamMsg{Serial: a.streamSerial, Final: true, Chunk: ollama.Response{Done: true, Calls: calls, Message: session.Message{Role: "assistant", Content: "looking"}}})

	last := a.Session.Messages[len(a.Session.Messages)-1]
	if len(a.calls) != 0 || !strings.HasPrefix(a.notice, "request rejected") || last.Call != nil || strings.Contains(last.Content, "private.example") {
		t.Fatalf("the refused call went on or was saved: %d calls, %q, %+v", len(a.calls), a.notice, last)
	}
}
