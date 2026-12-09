package ui

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/session"
)

// severally feeds an answer that asks for three commands at once.
func severally(a *App) {
	block := func(command string) string {
		return "```wraith-run\n{\"command\":\"" + command + "\",\"reason\":\"test\"}\n```"
	}
	a.generation, a.agentStopped = session.ID(), false
	a.busy = true
	a.receive(streamMsg{Final: true, Chunk: ollama.Response{Done: true, Further: []string{block("printf two"), block("printf three")}, Message: session.Message{Role: "assistant", Content: "three checks\n" + block("printf one")}}})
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
			t.Fatalf("the three requests did not finish: further=%d jobs=%d notice=%q", len(a.further), len(a.jobs.Snapshot()), a.notice)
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
	if a.popup == nil || a.proposal == nil || len(a.further) != 2 {
		t.Fatalf("the first request was not offered with two waiting: further=%d notice=%q", len(a.further), a.notice)
	}
	a.key(tea.KeyMsg{Type: tea.KeyEsc})
	said := ""
	for _, m := range a.Session.Messages {
		if m.Notice() {
			said += m.Content + "\n"
		}
	}
	if len(a.further) != 0 || a.proposal != nil || len(a.jobs.Snapshot()) != 0 || !strings.Contains(said, "2 more of the requests in that answer did not start: the user declined the one before them.") {
		t.Fatalf("the later requests were kept or not named: further=%d\n%s", len(a.further), said)
	}
}
