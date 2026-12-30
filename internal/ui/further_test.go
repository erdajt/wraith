package ui

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/session"
)

// severally feeds an answer that asks for three calls at once, and waits until the user is asked about the first.
func severally(t *testing.T, a *App) {
	t.Helper()
	var calls []session.Call
	for _, key := range []string{"one", "two", "three"} {
		calls = append(calls, session.Call{Name: "work", Arguments: json.RawMessage(`{"key":"` + key + `"}`)})
	}
	a.busy = true
	cmd := a.receive(streamMsg{Final: true, Chunk: ollama.Response{Done: true, Calls: calls, Message: session.Message{Role: "assistant", Content: "three checks"}}})
	plays(t, a, cmd, "the first question", func() bool { return a.asking() != nil })
}

// TestSeveralRequestsOfOneAnswerRunInTheirOrderBeforeTheModelIsAskedAgain gives each request an answer of its
// own with its result after it, and spends one model call on all three.
func TestSeveralRequestsOfOneAnswerRunInTheirOrderBeforeTheModelIsAskedAgain(t *testing.T) {
	a := askingApp(t)
	seen := requests(a)
	severally(t, a)
	ran := func() (n int) {
		for _, m := range a.Session.Messages {
			if m.Evidence != nil {
				n++
			}
		}
		return n
	}
	for n := range 3 {
		picks(t, a, a.conversation, "run")
		pump(t, a, "the next question or the reply", func() bool { return ran() == n+1 && (n == 2 && !a.busy || a.asking() != nil && !a.asking().answered) })
	}
	var order []string
	for _, m := range a.Session.Messages {
		for _, word := range []string{"one", "two", "three"} {
			if m.Role == "assistant" && m.Call != nil && strings.Contains(string(m.Call.Arguments), `"`+word) {
				order = append(order, "asks "+word)
			}
			if m.Evidence != nil && strings.Contains(m.Evidence.Command, word) {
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
	a := askingApp(t)
	requests(a)
	severally(t, a)
	if len(a.waitingCalls()) != 2 {
		t.Fatalf("the first request was not offered with two waiting: waiting=%d notice=%q", len(a.waitingCalls()), a.notice)
	}
	perform(a, presses(a, "esc"))
	pump(t, a, "the end of the turn", func() bool { return a.agentStopped })
	said := ""
	for _, m := range a.Session.Messages {
		if m.Notice() {
			said += m.Content + "\n"
		}
	}
	if len(a.waitingCalls()) != 0 || a.taken() != nil || len(a.jobs.Snapshot()) != 0 || !strings.Contains(said, "2 more of the requests in that answer did not start: the one before them was declined.") {
		t.Fatalf("the later requests were kept or not named: waiting=%d\n%s", len(a.waitingCalls()), said)
	}
}

// TestALaterRequestOfAnAnswerKeepsItsPrivateValuesHidden saves the reference in place of the value it stands for.
func TestALaterRequestOfAnAnswerKeepsItsPrivateValuesHidden(t *testing.T) {
	a := askingApp(t)
	requests(a)
	a.environmentCommand("set TARGET=two", false)
	a.popup = nil
	severally(t, a)
	picks(t, a, a.conversation, "run")
	pump(t, a, "the second question", func() bool { return a.asking() != nil && !a.asking().answered && len(a.waitingCalls()) == 1 })
	last := a.Session.Messages[len(a.Session.Messages)-1]
	if last.Call == nil || last.Content != "" || !strings.Contains(string(last.Call.Arguments), "wraith::TARGET") || strings.Contains(string(a.taken().Arguments), "two") {
		t.Fatalf("the second request was not saved with its value hidden: %+v", last)
	}
}
