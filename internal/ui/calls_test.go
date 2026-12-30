package ui

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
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

// TestFailedCompactionTakesTheQuestionOfItsCallAlong leaves no question without the call that asked it, and answers
// that once.
func TestFailedCompactionTakesTheQuestionOfItsCallAlong(t *testing.T) {
	a := askingApp(t)
	a.Prompt.Set("half a thought")
	id := asksAbout(t, a, "alpha")
	failCompaction(a)
	if a.held != nil || a.taken() != nil || !a.agentStopped {
		t.Fatalf("the question outlived its call: held=%v call=%v", a.held != nil, a.taken() != nil)
	}
	if told := answersTo(a.Session, id); len(told) != 1 || !strings.Contains(told[0].Content, "compaction failed") {
		t.Fatalf("the call was not answered once: %+v", told)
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
	a := askingApp(t)
	a.Prompt.Set("half a thought")
	id := asksAbout(t, a, "alpha")
	a.pendingPrompt = "a long prompt"
	a.declineOverflow()
	if a.pendingPrompt != "" || a.taken() == nil || a.held == nil || len(answersTo(a.Session, id)) != 0 {
		t.Fatalf("the waiting request went with the prompt: %+v", a.Session.Messages)
	}
}

// TestFailedCompactionTellsOfAFileThatWasChanged says to read a file again when the reply about its change is lost.
func TestFailedCompactionTellsOfAFileThatWasChanged(t *testing.T) {
	a, _ := changing(t)
	start := put(a, "notes.txt", "after")
	a.visualMode = "v"
	runWorkspace(t, a, start, func(ctx context.Context, loop func(func() tea.Cmd)) error {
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

// TestALateReplyReadsWhatItsCallWasMadeWith also after the request was prepared anew, and names the file meanwhile.
func TestALateReplyReadsWhatItsCallWasMadeWith(t *testing.T) {
	a, _ := changing(t)
	start := put(a, "notes.txt", "after")
	a.visualMode = "v"
	runWorkspace(t, a, start, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		return settled(ctx, loop, func() bool { return a.made() != nil && a.made().result != nil })
	})
	pending, call := a.taken(), a.made()
	if about := pending.about(); filepath.Base(about) != "notes.txt" {
		t.Errorf("the call is said to be about %q", about)
	}
	pending.prepared = &preparedCall{}
	if late := call.reply(toolResult{text: "done"}); late.change == nil || late.change.Path != call.prepared.change.Path {
		t.Fatalf("the reply lost the change of its call: %+v", late.change)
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

// TestClearClosesTheQuestionOfTheConversationBefore does not leave a dialog about a call of another conversation.
func TestClearClosesTheQuestionOfTheConversationBefore(t *testing.T) {
	a := askingApp(t)
	asksAbout(t, a, "alpha")
	plays(t, a, a.sessionCommand("clear", ""), "the end of the question", func() bool { return a.asking() == nil })
	if a.popup != nil || a.held != nil || a.taken() != nil || len(a.Session.Messages) != 0 {
		t.Fatalf("the question is still open: %+v held=%v %q", a.popup, a.held != nil, a.notice)
	}
}

// TestACallIsKeptBesideItsTextAndItsResultNamesIt saves what a model wrote as a block as a call, with its private
// value as a reference, and ties the reply to it.
func TestACallIsKeptBesideItsTextAndItsResultNamesIt(t *testing.T) {
	a := pluginFixture(t, inlineTools)
	private(a, "TARGET=private.example")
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

// TestAnAnsweredCallLeavesTheText whatever it asked for, and nothing else goes with it.
func TestAnAnsweredCallLeavesTheText(t *testing.T) {
	text := "Fill in the host:\n\n```wraith-tool\n{\"tool\":\"extension\",\"name\":\"request_command\",\"arguments\":{\"command\":\"ping <host>\",\"reason\":\"an example\"}}\n```"
	call := &session.Call{ID: "call_a", Name: "request_command", Arguments: json.RawMessage(`{"command":"ssh <host>","reason":"sign in"}`)}
	messages := []session.Message{{Role: "assistant", Content: text, Call: call}, {Role: "notice", Content: "the command has a place nobody filled in", Call: &session.Call{ID: "call_a"}}}
	if shown := display(messages, 0); strings.Contains(shown, "ssh") || !strings.Contains(shown, "ping <host>") {
		t.Fatalf("the answered request is shown as %q", shown)
	}
	if waiting := display(messages[:1], 0); !strings.Contains(waiting, "ssh <host>") {
		t.Fatalf("the waiting request is not shown: %q", waiting)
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
	if len(a.calls) != 0 || !strings.HasPrefix(a.notice, "request rejected: private values and references cannot change") || last.Call != nil || strings.Contains(last.Content, "private.example") {
		t.Fatalf("the refused call went on or was saved: %d calls, %q, %+v", len(a.calls), a.notice, last)
	}
}
