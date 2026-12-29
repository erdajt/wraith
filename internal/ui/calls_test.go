package ui

import (
	"context"
	"errors"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/session"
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
	a.continueEvidence()
	if a.busy || a.made() != call {
		t.Fatal("the model was called before the call had its reply")
	}
	a.Update(answer(call, "the answer"))
	drain(t, a)
	if found := answers(a); len(found) != 1 || found[0].Evidence.Output != "the answer" {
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
