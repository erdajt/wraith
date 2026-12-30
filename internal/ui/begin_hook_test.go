package ui

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/session"
)

// preparing is a begin hook that answers when the test says so.
type preparing struct {
	times  int
	ctx    context.Context
	settle func(beginning, error) tea.Cmd
}

func (h *preparing) hook(ctx context.Context, settle func(beginning, error) tea.Cmd) tea.Cmd {
	h.times, h.ctx, h.settle = h.times+1, ctx, settle
	return nil
}

// TestAPromptWaitsForItsHook asks once and keeps the words after an error. an answer that comes twice, or after the
// prompt was taken back or wraith closed, sends nothing.
func TestAPromptWaitsForItsHook(t *testing.T) {
	a := fixture(t)
	seen := replies(a, func(string) string { return "done" })
	h := &preparing{}
	a.begin = h.hook
	a.Prompt.Set("words")
	a.submit()
	for range 3 {
		a.Update(tick(time.Now()))
	}
	if h.times != 1 || len(a.Session.Messages) != 0 {
		t.Fatalf("asked %d times, %d messages", h.times, len(a.Session.Messages))
	}

	first := *h
	first.settle(nil, errors.New("not now"))
	a.Update(tick(time.Now()))
	if h.times != 1 || !a.admission.failed || !strings.Contains(a.notice, "prompt preparation failed: not now") || !slices.Equal(a.queued, []string{"words"}) || first.ctx.Err() == nil {
		t.Fatalf("after an error: asked %d times, %q, queued %q", h.times, a.notice, a.queued)
	}
	a.runCommand("retry")
	first.settle(nil, nil)
	if h.times != 2 || len(a.Session.Messages) != 0 {
		t.Fatal("an old answer was taken for the new question")
	}
	if a.runCommand("retry"); h.times != 2 || !strings.Contains(a.notice, "still being prepared") {
		t.Fatalf("a second retry: asked %d times, %q", h.times, a.notice)
	}
	h.settle(func(s *session.Session) (func(), error) {
		s.Pins = []string{"added"}
		return func() { a.notice = "saved" }, nil
	}, nil)
	h.settle(nil, nil)
	if saved, err := a.Store.Load(a.Session.ID); err != nil || a.notice != "saved" || !slices.Equal(saved.Pins, []string{"added"}) || !slices.Equal(users(saved), []string{"words"}) {
		t.Fatalf("what the hook added was not saved with the prompt: %v %+v %q", err, saved, a.notice)
	}
	drain(t, a)

	a.Prompt.Set("taken back")
	a.submit()
	a.cancelAdmission()
	if h.ctx.Err() == nil {
		t.Fatal("the hook goes on for a prompt that was taken back")
	}
	h.settle(nil, nil)
	if len(users(a.Session)) != 1 {
		t.Fatal("a prompt that was taken back was sent")
	}
	a.queued = nil
	a.Prompt.Set("too late")
	a.submit()
	a.Close()
	if h.ctx.Err() == nil {
		t.Fatal("the hook goes on after closing")
	}
	h.settle(nil, nil)
	if h.times != 4 || len(users(a.Session)) != 1 || len(*seen) != 1 {
		t.Fatalf("asked %d times, sent after closing: %q", h.times, users(a.Session))
	}
}

// TestAHookAnswersForTheConversationItWasAskedFor sends the prompt of an agent beside the screen, not one on it.
func TestAHookAnswersForTheConversationItWasAskedFor(t *testing.T) {
	a := fixture(t)
	replies(a, func(string) string { return "done" })
	h := &preparing{}
	a.begin = h.hook
	c := begin(t, a, conversationSpec{Prompt: "look"})
	h.settle(nil, nil)
	if !slices.Equal(users(c.Session), []string{"look"}) || len(a.Session.Messages) != 0 {
		t.Fatalf("the agent has %q, the screen %q", users(c.Session), users(a.Session))
	}
	ended(t, a, c)
}

// TestTakingAPromptBackStopsTheReadOfItsFileHistory frees file history for others sooner.
func TestTakingAPromptBackStopsTheReadOfItsFileHistory(t *testing.T) {
	a := fixture(t)
	a.admission = &promptAdmission{session: a.Session.ID, directAt: -1}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	a.beginFiles(ctx, nil)
	read := <-a.historyWork.phase.result
	a.historyWork.phase.result <- read
	if !errors.Is(read.prompt.err, context.Canceled) {
		t.Fatalf("the read went on: %v", read.prompt.err)
	}
}

// TestAReadForAPromptTakenBackSaysNothingAboutFileHistory does not hold back results of commands as if it had failed.
func TestAReadForAPromptTakenBackSaysNothingAboutFileHistory(t *testing.T) {
	a := fixture(t)
	a.Prompt.Set("taken back")
	result := a.submit()()
	a.cancelAdmission()
	a.Update(result)
	if a.historyWork != nil || a.readiness.known || a.readiness.failed {
		t.Fatalf("the read counts: %+v", a.readiness)
	}
}

// TestAPromptThatJoinsATurnKeepsTheGroupOfItsFiles starts a new group only with a new turn.
func TestAPromptThatJoinsATurnKeepsTheGroupOfItsFiles(t *testing.T) {
	for _, joins := range []bool{true, false} {
		a := fixture(t)
		replies(a, func(string) string { return "done" })
		a.generation, a.agentStopped = session.ID(), false
		a.captureRoot, a.captureGeneration, a.captureBoundary = a.Session.ID, a.generation, 7
		if joins {
			a.queued = []string{"also this"}
			a.continueEvidence()
		} else {
			a.Prompt.Set("something new")
			a.submit()
		}
		admitted(t, a, a.conversation)
		if len(users(a.Session)) != 1 || (a.captureBoundary == 7) != joins || a.captureGeneration != a.generation {
			t.Fatalf("joins %t: the group is %d", joins, a.captureBoundary)
		}
		if !a.readinessCurrent(a.readiness) {
			t.Fatalf("joins %t: file history would be read again", joins)
		}
		drain(t, a)
	}
}
