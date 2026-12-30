package ui

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/runner"
	"github.com/erdajt/wraith/internal/session"
)

// pump feeds events and ticks to the workspace until done reports true.
func pump(t *testing.T, a *App, what string, done func() bool) {
	t.Helper()
	plays(t, a, nil, what, done)
}

// TestBackgroundConversationRunsWithoutTouchingTheOneOnScreen drives a second conversation from its first prompt,
// through a call the user allows, to its final reply, while the conversation on screen is in the middle of a reply
// with the same stream serial, an open menu, a draft and a job of its own finishing in the same tick.
func TestBackgroundConversationRunsWithoutTouchingTheOneOnScreen(t *testing.T) {
	a := askingApp(t)
	a.Client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
		var body ollama.Request
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			return nil, err
		}
		all := ""
		for _, m := range body.Messages {
			all += m.Content + "\n"
		}
		switch {
		case !strings.Contains(all, "find the answer"):
			return response(`{"done":true,"message":{"role":"assistant","content":"reply on screen"}}`), nil
		case strings.Contains(all, "worked on alpha"):
			return response(`{"done":true,"message":{"role":"assistant","content":"the answer is 42"}}`), nil
		default:
			content, _ := json.Marshal(worksOn)
			return response(`{"done":true,"message":{"role":"assistant","content":` + string(content) + `}}`), nil
		}
	})

	shown := a.shown
	a.Session.Messages = []session.Message{{Role: "user", Content: "question on screen"}}
	a.generation, a.agentStopped = session.ID(), false
	a.busy, a.streamSerial, a.phase = true, 1, "responding"
	a.partial = session.Message{Role: "assistant", Content: "half a rep"}
	a.popup = &menu{Kind: "settings", Title: "settings"}
	a.notice = "notice on screen"
	a.Prompt.Set("draft on screen")
	draft, menuOpen := *a.Prompt, a.popup

	agent := &conversation{Session: session.New(a.Session.Model), Client: a.Client, Info: a.Info}
	agent.Session.Directory, agent.Session.Provider = a.Directory, a.Session.Provider
	a.background = map[string]*conversation{agent.Session.ID: agent}
	a.within(agent, func() tea.Cmd {
		a.Session.Messages = append(a.Session.Messages, session.Message{Role: "user", Content: "find the answer"})
		a.generation, a.agentStopped = session.ID(), false
		return a.startChat()
	})
	if !agent.busy || agent.streamSerial != shown.streamSerial {
		t.Fatalf("background request did not start with the same serial: busy=%t serial=%d", agent.busy, agent.streamSerial)
	}

	untouched := func(when string) {
		t.Helper()
		if a.conversation != shown || !a.busy || a.partial.Content != "half a rep" || a.popup != menuOpen || a.notice != "notice on screen" || len(a.Session.Messages) != 1 {
			t.Fatalf("%s: the conversation on screen changed: busy=%t partial=%q notice=%q messages=%d", when, a.busy, a.partial.Content, a.notice, len(a.Session.Messages))
		}
		if a.Prompt.String() != draft.String() || a.Prompt.Pos != draft.Pos || a.Prompt.Mode != draft.Mode || a.held != nil || a.taken() != nil {
			t.Fatalf("%s: the user's input or pending request changed", when)
		}
	}

	pump(t, a, "the agent's request", func() bool { return agent.held != nil })
	untouched("after the agent asked for a call")
	if agent.popup != nil || agent.taken() == nil || agent.Session.Messages[1].Call == nil || !strings.Contains(string(agent.Session.Messages[1].Call.Arguments), "alpha") {
		t.Fatal("the agent's request was not held with its own conversation")
	}

	perform(a, a.within(agent, func() tea.Cmd {
		open := a.held.open
		a.held = nil
		open()
		if a.asking() == nil {
			t.Fatal("the agent's question did not open in its own conversation")
		}
		return a.popup.Asks.answer(a.popup, "run")
	}))
	untouched("after the agent's call was let through")

	own := runner.Record{ID: session.ID(), Session: shown.Session.ID, Generation: shown.generation, Agent: true, ShareOutput: true, Command: "id", Status: "completed", Output: "uid=1000\n", Finished: time.Now()}
	a.pendingRuns[own.ID] = own
	pump(t, a, "the agent's final reply", func() bool {
		n := len(agent.Session.Messages)
		return !agent.busy && n > 0 && agent.Session.Messages[n-1].Content == "the answer is 42"
	})
	untouched("after the agent finished")

	if n := len(agent.Session.Messages); n != 4 || !agent.Session.Messages[2].Notice() || !strings.Contains(agent.Session.Messages[2].Content, "worked on alpha") {
		t.Fatalf("the agent's conversation is not prompt, request, result, reply: %+v", agent.Session.Messages)
	}
	if saved, err := a.Store.Load(agent.Session.ID); err != nil || len(saved.Messages) != 4 {
		t.Fatalf("the agent's conversation was not saved: %v", err)
	}
	if _, pending := a.pendingRuns[own.ID]; !pending {
		t.Fatal("the agent's turn took a job of the conversation on screen")
	}

	a.Update(streamMsg{owner: shown, Serial: 1, Final: true, Chunk: ollama.Response{Done: true, Message: session.Message{Role: "assistant", Content: "full reply"}}})
	a.popup = nil
	pump(t, a, "the job on screen", func() bool { return len(a.Session.DeliveredRuns) == 1 && !a.busy })
	for _, message := range a.Session.Messages {
		if strings.Contains(message.Content, "worked on alpha") || strings.Contains(message.Content, "the answer is") {
			t.Fatalf("the agent's work leaked onto the screen: %q", message.Content)
		}
	}
	if a.Session.Messages[1].Content != "full reply" || !strings.Contains(a.Session.Messages[2].Content, "uid=1000") || a.Prompt.String() != "draft on screen" {
		t.Fatalf("the conversation on screen lost its own reply, job or draft: %+v", a.Session.Messages)
	}
}

// TestStreamEventsReachOnlyTheirOwnConversation covers two conversations whose streams carry the same serial.
func TestStreamEventsReachOnlyTheirOwnConversation(t *testing.T) {
	a := fixture(t)
	other := &conversation{Session: session.New(a.Session.Model), Client: a.Client, busy: true, streamSerial: 1}
	a.background = map[string]*conversation{other.Session.ID: other}
	a.busy, a.streamSerial = true, 1

	a.Update(streamMsg{owner: other, Serial: 1, Chunk: ollama.Response{Message: session.Message{Content: "theirs"}}})
	a.Update(streamMsg{Serial: 1, Chunk: ollama.Response{Message: session.Message{Content: "ours"}}})
	a.Update(progressMsg{owner: other, phase: "their phase"})
	if a.partial.Content != "ours" || other.partial.Content != "theirs" || other.phase != "their phase" || a.phase == "their phase" {
		t.Fatalf("stream events crossed conversations: %q %q", a.partial.Content, other.partial.Content)
	}
	if a.conversation != a.shown {
		t.Fatal("the conversation on screen was not restored")
	}
}

// TestWorkspaceGuardsCountEveryConversation refuses a reload while any conversation still has work in flight.
func TestWorkspaceGuardsCountEveryConversation(t *testing.T) {
	a := fixture(t)
	other := &conversation{Session: session.New(a.Session.Model), busy: true}
	a.background = map[string]*conversation{other.Session.ID: other}
	if !a.working() {
		t.Fatal("a busy background conversation was not counted")
	}
	a.reloadPlugins()
	if !strings.HasPrefix(a.notice, "the packages stay while ") || !strings.HasSuffix(a.notice, " is working · /cancel ends that, then /reload") {
		t.Fatalf("reload started under a background request: %q", a.notice)
	}
	if a.askBare(); a.popup != nil || !strings.Contains(a.notice, "then /bare") {
		t.Fatalf("the user is asked what cannot be done: %q", a.notice)
	}
	other.label = "scout"
	third := &conversation{Session: session.New(a.Session.Model), label: "mapper", busy: true}
	a.background[third.Session.ID] = third
	if a.reloadPlugins(); !strings.Contains(a.notice, "mapper") || !strings.Contains(a.notice, "scout") || !strings.Contains(a.notice, " are working · ") {
		t.Fatalf("who works is not named: %q", a.notice)
	}
	delete(a.background, third.Session.ID)
	stopped := false
	other.cancel = func() { stopped = true }
	a.Close()
	if !stopped {
		t.Fatal("quitting left a background request running")
	}
}

// TestAWaitIsEndedOnlyByItsOwnConversation keeps one conversation's tick from dropping another's waited command.
func TestAWaitIsEndedOnlyByItsOwnConversation(t *testing.T) {
	a := fixture(t)
	requests(a)
	other := &conversation{Session: session.New(a.Session.Model), Client: a.Client, generation: session.ID()}
	a.background = map[string]*conversation{other.Session.ID: other}
	record := runner.Record{ID: session.ID(), Session: other.Session.ID, Generation: other.generation, Shell: "/bin/sh", Command: "sleep 30", Agent: true, ShareOutput: true, Background: true}
	if err := a.jobs.Start(t.Context(), record, time.Minute); err != nil {
		t.Fatal(err)
	}
	a.awaited[record.ID] = time.Now().Add(-time.Hour)

	a.syncJobs()
	if _, waiting := a.awaited[record.ID]; !waiting || len(a.Session.Messages) != 0 {
		t.Fatal("the conversation on screen ended another conversation's wait")
	}
	a.within(other, a.advance)
	pump(t, a, "the receipt", func() bool { return !other.busy })
	if _, waiting := a.awaited[record.ID]; waiting || len(other.Session.Messages) == 0 || other.Session.Messages[0].Evidence == nil || other.Session.Messages[0].Evidence.Kind != "started" {
		t.Fatal("the owning conversation did not get the receipt for its overdue command")
	}
}

// TestModelWorkEventsHaveOneReader keeps two chunks of one reply from being delivered out of order.
func TestModelWorkEventsHaveOneReader(t *testing.T) {
	a := fixture(t)
	a.busy, a.streamSerial = true, 1
	chunk := func(text string) streamMsg {
		return streamMsg{Serial: 1, Chunk: ollama.Response{Message: session.Message{Content: text}}}
	}
	reader := a.next()
	if reader == nil || a.next() != nil {
		t.Fatal("model work did not get exactly one reader")
	}
	a.post(chunk("a"))
	a.post(streamMsg{Serial: 0, Chunk: ollama.Response{Message: session.Message{Content: "old"}}})
	a.post(chunk("b"))
	for range 3 {
		_, cmd := a.Update(reader())
		if cmd == nil {
			t.Fatal("the reader was not passed on")
		}
		if reader = a.listen(); a.next() != nil {
			t.Fatal("an event armed a second reader")
		}
	}
	if a.partial.Content != "ab" {
		t.Fatalf("the reply arrived as %q", a.partial.Content)
	}
}

// TestBackgroundQueueNeverReachesTheDraft keeps a failed background reply from writing into what the user is typing.
func TestBackgroundQueueNeverReachesTheDraft(t *testing.T) {
	a := fixture(t)
	a.Prompt.Set("draft on screen")
	other := &conversation{Session: session.New(a.Session.Model), Client: a.Client, busy: true, streamSerial: 3, queued: []string{"queued for the agent"}}
	other.cancel = func() {}
	a.background = map[string]*conversation{other.Session.ID: other}

	a.Update(streamMsg{owner: other, Serial: 3, Final: true, Err: errors.New("connection reset")})
	if a.Prompt.String() != "draft on screen" || len(other.queued) != 1 || other.busy {
		t.Fatalf("a background failure reached the draft: %q %v", a.Prompt.String(), other.queued)
	}
}
