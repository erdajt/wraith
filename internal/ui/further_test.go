package ui

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/contextual"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/session"
)

// severally feeds an answer that asks for three commands at once.
func severally(a *App) {
	var calls []session.Call
	for _, command := range []string{"printf one", "printf two", "printf three"} {
		calls = append(calls, session.Call{Name: contextual.CommandTool, Arguments: json.RawMessage(`{"command":"` + command + `","reason":"test"}`)})
	}
	content := contextual.Put(session.Message{Role: "assistant", Content: "three checks", Call: &calls[0]})
	a.generation, a.agentStopped = session.ID(), false
	a.busy = true
	a.receive(streamMsg{Final: true, Chunk: ollama.Response{Done: true, Calls: calls, Message: session.Message{Role: "assistant", Content: content}}})
}

// TestSeveralRequestsOfOneAnswerRunInTheirOrderBeforeTheModelIsAskedAgain gives each request an answer of its
// own with its result after it, and spends one model call on all three.
func TestSeveralRequestsOfOneAnswerRunInTheirOrderBeforeTheModelIsAskedAgain(t *testing.T) {
	a := fixture(t)
	seen := requests(a)
	a.runCommand("/mode dangerous")
	severally(a)
	deadline := time.After(5 * time.Second)
	polling := time.NewTicker(5 * time.Millisecond)
	defer polling.Stop()
	ran := func() (n int) {
		for _, m := range a.Session.Messages {
			if m.Evidence != nil {
				n++
			}
		}
		return n
	}
	for ran() < 3 || a.busy {
		select {
		case now := <-polling.C:
			a.Update(tick(now))
		case msg := <-a.events:
			a.Update(msg)
		case <-deadline:
			t.Fatalf("the three requests did not finish: waiting=%d jobs=%d notice=%q", len(a.waitingCalls()), len(a.jobs.Snapshot()), a.notice)
		}
	}
	var order []string
	for _, m := range a.Session.Messages {
		for _, word := range []string{"one", "two", "three"} {
			if m.Role == "assistant" && strings.Contains(m.Content, "printf "+word) {
				order = append(order, "asks "+word)
			}
			if m.Evidence != nil && strings.Contains(m.Evidence.Command, "printf "+word) {
				order = append(order, "ran "+word)
			}
		}
	}
	if got := strings.Join(order, ", "); got != "asks one, ran one, asks two, ran two, asks three, ran three" || len(*seen) != 1 {
		t.Fatalf("the requests did not run in their order with one model call: %s · calls %d", got, len(*seen))
	}
}

// TestADeclinedRequestDropsTheOnesAfterItAndSaysSo keeps the later requests of an answer from running once the
// user has turned one down.
func TestADeclinedRequestDropsTheOnesAfterItAndSaysSo(t *testing.T) {
	a := fixture(t)
	requests(a)
	severally(a)
	if a.popup == nil || a.proposal == nil || len(a.waitingCalls()) != 2 {
		t.Fatalf("the first request was not offered with two waiting: waiting=%d notice=%q", len(a.waitingCalls()), a.notice)
	}
	a.key(tea.KeyMsg{Type: tea.KeyEsc})
	said := ""
	for _, m := range a.Session.Messages {
		if m.Notice() {
			said += m.Content + "\n"
		}
	}
	if len(a.waitingCalls()) != 0 || a.proposal != nil || len(a.jobs.Snapshot()) != 0 || !strings.Contains(said, "2 more of the requests in that answer did not start: the user declined the one before them.") {
		t.Fatalf("the later requests were kept or not named: waiting=%d\n%s", len(a.waitingCalls()), said)
	}
}

// TestALaterRequestOfAnAnswerKeepsItsPrivateValuesHidden saves the reference in place of the value it stands for.
func TestALaterRequestOfAnAnswerKeepsItsPrivateValuesHidden(t *testing.T) {
	a := fixture(t)
	requests(a)
	a.environmentCommand("set TARGET=two", false)
	a.popup = nil
	severally(a)
	a.approvalAction("run")
	finishJobs(t, a)
	last := a.Session.Messages[len(a.Session.Messages)-1]
	if last.Role != "assistant" || !strings.Contains(last.Content, "printf wraith::TARGET") || a.proposal == nil || a.proposal.Command != "printf wraith::TARGET" {
		t.Fatalf("the second request was not saved with its value hidden: %q", last.Content)
	}
}
