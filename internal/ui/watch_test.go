package ui

import (
	"net/http"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/session"
)

// TestAnAgentComesOnScreenAndTheUserTalksToIt opens a working agent in place of the user's conversation, which
// keeps what it has: what the user sends goes to the agent, at work or woken from its rest, and the way back
// leaves the user's conversation as it was.
func TestAnAgentComesOnScreenAndTheUserTalksToIt(t *testing.T) {
	a := fixture(t)
	a.focus = "chat"
	seen := replies(a, func(all string) string {
		switch {
		case strings.Contains(all, "once more"):
			return "third reply"
		case strings.Contains(all, "and another thing"):
			return "second reply"
		}
		return "first reply"
	})
	a.Session.Messages = []session.Message{{Role: "user", Content: "question on screen"}}
	mine := a.conversation
	c := begin(t, a, conversationSpec{Prompt: "first", Label: "scout"})

	a.runCommand("resume " + c.Session.ID)
	if a.shown != c || a.conversation != c || a.home != mine {
		t.Fatalf("a working agent did not come on screen: %q", a.notice)
	}
	if text := ansi.Strip(a.View()); !strings.Contains(text, "agent 1/1 · scout · working") || !strings.Contains(text, "to scout") || strings.Contains(text, "question on screen") {
		t.Fatalf("the screen does not show the agent's conversation as an agent's:\n%s", text)
	}
	if a.runCommand("clear"); a.shown != c || !strings.Contains(a.notice, "belongs to your own conversation") || len(mine.Session.Messages) != 1 {
		t.Fatalf("a command for the user's conversation ran on an agent: %q", a.notice)
	}

	a.Prompt.Set("and another thing")
	a.submit()
	if len(c.queued) != 1 || a.Prompt.String() != "" || len(mine.queued) != 0 {
		t.Fatalf("what the user sent did not go to the agent on screen: %q", a.notice)
	}
	if report := ended(t, a, c); report.Reply != "second reply" {
		t.Fatalf("the agent did not answer the user before it reported: %+v", report)
	}
	if last := (*seen)[len(*seen)-1]; strings.Count(last, userSpeaks) != 1 || strings.Index(last, userSpeaks) > strings.Index(last, "and another thing") {
		t.Fatalf("the agent was not told that the user writes to it now: %q", last)
	}
	if text := ansi.Strip(a.View()); a.shown != c || !strings.Contains(text, "scout · at rest") || !strings.Contains(text, "second reply") {
		t.Fatalf("an agent that ended left the screen or lost its words:\n%s", text)
	}

	a.Prompt.Set("once more")
	a.submit()
	woken := a.shown
	if woken == c || woken.Session.ID != c.Session.ID || a.background[c.Session.ID] != woken || a.home != mine {
		t.Fatalf("a prompt did not wake the agent at rest: %q", a.notice)
	}
	pump(t, a, "the woken agent's rest", func() bool { return woken.ended })
	if text := shown(a); !strings.Contains(text, "third reply") || len(*seen) != 3 {
		t.Fatalf("the woken agent did not answer on screen (%d calls):\n%s", len(*seen), text)
	}

	a.runCommand("resume")
	if a.shown != mine || a.home != nil || len(mine.Session.Messages) != 1 || !strings.Contains(shown(a), "question on screen") {
		t.Fatalf("the way back did not lead to the user's conversation as it was: %q", a.notice)
	}
}

// TestKeysStepThroughTheConversationAndItsAgents goes around the user's conversation and its agents with the
// two keys, and with gt and gT in the conversation.
func TestKeysStepThroughTheConversationAndItsAgents(t *testing.T) {
	a := fixture(t)
	replies(a, func(string) string { return "ok" })
	mine := a.conversation
	if a.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'l'}, Alt: true}); a.shown != mine || !strings.Contains(a.notice, "started no agents") {
		t.Fatalf("a conversation without agents went somewhere: %q", a.notice)
	}
	first := begin(t, a, conversationSpec{Prompt: "go", Label: "scout"})
	second := begin(t, a, conversationSpec{Prompt: "go", Label: "mapper"})
	next, previous := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'l'}, Alt: true}, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'h'}, Alt: true}

	for i, want := range []*conversation{first, second, mine, first} {
		if a.key(next); a.shown != want {
			t.Fatalf("step %d forward is on %q: %q", i, a.shown.label, a.notice)
		}
	}
	if a.key(previous); a.shown != mine || a.home != nil {
		t.Fatalf("a step back from the first agent is not the user's conversation: %q", a.notice)
	}
	a.focus = "chat"
	a.chatKey(key("g"))
	if a.chatKey(key("T")); a.shown != second {
		t.Fatalf("gT did not step back around the end: %q", a.notice)
	}
	a.focus = "chat"
	a.chatKey(key("g"))
	if a.chatKey(key("t")); a.shown != mine {
		t.Fatalf("gt did not step forward to the user's conversation: %q", a.notice)
	}
}

// TestTheJobsListOpensAndStopsWhatRuns counts the seconds of what runs, opens the conversation of an agent's
// task and stops a job where the cursor is, without leaving the list.
func TestTheJobsListOpensAndStopsWhatRuns(t *testing.T) {
	a := fixture(t)
	replies(a, func(string) string { return "ok" })
	mine := a.conversation
	a.approve(proposal{Command: "sleep 30"})
	a.runApproved()
	drain(t, a)
	task := a.activeRun.ID
	c := begin(t, a, conversationSpec{Prompt: "go", Label: "scout", Job: task})

	a.runCommand("jobs")
	if a.popup == nil || len(a.popup.Items) != 1 || !strings.Contains(a.popup.Items[0].Detail, "running") || !strings.Contains(a.popup.Items[0].Detail, "agent working") {
		t.Fatalf("the list does not show a running task with its agent: %+v %q", a.popup, a.notice)
	}
	if a.menuKey(tea.KeyMsg{Type: tea.KeyEnter}); a.shown != c || a.home != mine {
		t.Fatalf("enter on an agent's task did not open its conversation: %q", a.notice)
	}
	a.runCommand("resume")

	a.runCommand("jobs")
	a.menuKey(key("x"))
	if a.popup == nil || a.popup.Kind != "jobs" {
		t.Fatal("stopping a job closed the list")
	}
	finishJobs(t, a)
	pump(t, a, "the agent's end", func() bool { return c.ended })
	if a.refreshJobs(); !strings.Contains(a.popup.Items[0].Detail, "cancelled") || strings.Contains(a.popup.Items[0].Detail, "agent") {
		t.Fatalf("the list still shows a stopped task as running: %+v", a.popup.Items[0])
	}
}

// TestExtensionsReadTheStatusAndStopAnAgent gives a callback what a status line and a page of agents draw from,
// stops a working agent by its name, and closes a floating page when a shell opens over it.
func TestExtensionsReadTheStatusAndStopAnAgent(t *testing.T) {
	a := fixture(t)
	hold := make(chan struct{})
	t.Cleanup(func() { close(hold) })
	a.Client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
		select {
		case <-hold:
		case <-r.Context().Done():
		}
		return nil, r.Context().Err()
	})
	c := begin(t, a, conversationSpec{Prompt: "go", Label: "scout"})
	status := a.statusSnapshot()
	agents := status["agents"].([]map[string]any)
	if len(agents) != 1 || agents[0]["name"] != "scout" || agents[0]["state"] != "working" || agents[0]["on_screen"] != false || status["agents_working"] != 1 || status["agent"] != "" || status["mode"] == "" {
		t.Fatalf("the status does not say what the agent is doing: %+v", status)
	}
	a.watch("scout")
	if status = a.statusSnapshot(); status["agent"] != "scout" || status["agents"].([]map[string]any)[0]["on_screen"] != true {
		t.Fatalf("the status does not name the agent on screen: %+v", status)
	}
	a.watch("")

	a.stopNamed("Scout")
	pump(t, a, "the agent's end", func() bool { return c.ended })
	if report := *reports[c]; report.Reason != "stopped" || a.statusSnapshot()["agents"].([]map[string]any)[0]["state"] != "at rest" {
		t.Fatalf("an agent stopped by name did not end as stopped: %+v", report)
	}
	if a.stopNamed("scout"); !strings.Contains(a.notice, "at rest") {
		t.Fatalf("stopping an agent at rest said %q", a.notice)
	}
}
