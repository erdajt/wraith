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
		if strings.Contains(m.Content, "its reply was not kept") {
			t.Fatalf("a file that was never given is told as a reply that was lost: %q", m.Content)
		}
	}
}

// TestFailedCompactionTellsOfARequestAboutAFile answers the call once when nobody decided on it any more.
func TestFailedCompactionTellsOfARequestAboutAFile(t *testing.T) {
	for want, waiting := range map[string]func(*testing.T) *App{
		"the file the last tool call asked to read was not given to you: compaction failed before it was decided on": func(t *testing.T) *App {
			a, _ := readable(t, "blocks")
			runWorkspace(t, a, peek(a, true), func(ctx context.Context, loop func(func() tea.Cmd)) error {
				return settled(ctx, loop, func() bool { return a.quiet() })
			})
			return a
		},
		"the change the last tool call asked for was not made: compaction failed before it was decided on": func(t *testing.T) *App {
			a, _ := changing(t, "blocks")
			runWorkspace(t, a, put(a, "notes.txt", "after"), func(ctx context.Context, loop func(func() tea.Cmd)) error {
				return settled(ctx, loop, func() bool { return a.quiet() })
			})
			return a
		},
	} {
		a := waiting(t)
		id := a.taken().ID
		failCompaction(a)
		if told := answersTo(a.Session, id); len(told) != 1 || !strings.Contains(told[0].Content, want) || a.held != nil || a.taken() != nil || !a.agentStopped {
			t.Fatalf("%q was not told once: %+v", want, told)
		}
	}
}

// TestACallNobodyMakesRoomForIsAnswered covers one that was not made yet, one that is made again because a private
// value changed, and one whose reply waits, when compaction fails and when the user does not want it.
func TestACallNobodyMakesRoomForIsAnswered(t *testing.T) {
	for state, prepare := range map[string]func(*App){
		"not made": func(a *App) { a.cancelCall() },
		"value changed": func(a *App) {
			a.made().result = &toolReplyMsg{call: a.made(), evidence: &session.Evidence{Kind: "reply"}}
			a.Variables = variables.NewSnapshot([]variables.Entry{{Name: "TARGET", Value: "new.example"}}, nil)
		},
		"reply waits": func(a *App) {
			a.made().result = &toolReplyMsg{call: a.made(), evidence: &session.Evidence{Kind: "reply"}}
		},
	} {
		for why, end := range map[string]func(*App){"compaction failed": failCompaction, "the user declined to compact": func(a *App) { a.declineOverflow() }} {
			a := held(t)
			requests(a)
			prepare(a)
			id := a.taken().ID
			end(a)
			if told := answersTo(a.Session, id); len(told) != 1 || !strings.Contains(told[0].Content, why) || a.taken() != nil {
				t.Fatalf("%s, %s: %+v", state, why, told)
			}
		}
	}
}

// TestKeepingALongPromptLeavesWhatWaitsAlone declines to compact for a prompt, which no waiting request is about.
func TestKeepingALongPromptLeavesWhatWaitsAlone(t *testing.T) {
	a, _ := changing(t, "blocks")
	runWorkspace(t, a, put(a, "notes.txt", "after"), func(ctx context.Context, loop func(func() tea.Cmd)) error {
		return settled(ctx, loop, func() bool { return a.quiet() })
	})
	id := a.taken().ID
	a.pendingPrompt = "a long prompt"
	a.declineOverflow()
	if a.pendingPrompt != "" || a.taken() == nil || !a.quiet() || a.offered() == nil || len(answersTo(a.Session, id)) != 0 {
		t.Fatalf("the waiting change went with the prompt: %+v", a.Session.Messages)
	}
}

// TestDecliningToCompactKeepsACommandOfTheUser leaves its question where it can still be opened.
func TestDecliningToCompactKeepsACommandOfTheUser(t *testing.T) {
	a := held(t)
	requests(a)
	a.proposal = &proposal{Command: "printf mine"}
	a.held = a.commandQuestion("command approval", "", a.approveProposal)
	a.declineOverflow()
	if a.taken() != nil || a.proposal == nil || a.held == nil {
		t.Fatal("the user's command was left without its question")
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

// TestACallThatCannotBeHiddenStopsTheAnswer tells the user when a private value stands where it cannot be replaced,
// saves none of it, and makes none of the calls after it.
func TestACallThatCannotBeHiddenStopsTheAnswer(t *testing.T) {
	a := fixture(t)
	a.Variables = variables.NewSnapshot([]variables.Entry{{Name: "TARGET", Value: "private.example"}}, nil)
	a.proposal = &proposal{}
	calls := []session.Call{{Name: "lookup", Arguments: json.RawMessage(`{"private.example":"v"}`)}, {Name: "lookup", Arguments: json.RawMessage(`{"key":"b"}`)}}
	a.receive(streamMsg{Serial: a.streamSerial, Final: true, Chunk: ollama.Response{Done: true, Calls: calls, Message: session.Message{Role: "assistant", Content: "looking"}}})

	last := a.Session.Messages[len(a.Session.Messages)-1]
	if len(a.calls) != 0 || a.proposal != nil || !strings.HasPrefix(a.notice, "request rejected") || last.Call != nil || strings.Contains(last.Content, "private.example") {
		t.Fatalf("the refused call went on or was saved: %d calls, %q, %+v", len(a.calls), a.notice, last)
	}
}
