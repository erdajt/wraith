package ui

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/runner"
	"github.com/erdajt/wraith/internal/session"
)

// answersTo returns what the conversation holds under the id of a call besides the call itself.
func answersTo(s session.Session, id string) (told []session.Message) {
	for _, m := range s.Messages {
		if m.Role == "notice" && m.Call != nil && m.Call.ID == id {
			told = append(told, m)
		}
	}
	return told
}

// TestTheLimitAnswersTheCallItStops keeps the word about the calls behind it from taking its place.
func TestTheLimitAnswersTheCallItStops(t *testing.T) {
	a, _ := echoing(t, "")
	a.toolCalls = a.Config.Execution.ToolCalls
	answer := said("looking")
	for range 2 {
		answer.Calls = append(answer.Calls, session.Call{Name: "inspect", Arguments: json.RawMessage(inspected)})
	}
	a.receive(streamMsg{Serial: a.streamSerial, Final: true, Chunk: answer})
	m := a.Session.Messages
	if len(m) != 3 || m[1].Call == nil || m[1].Call.ID != m[0].Call.ID || !strings.Contains(m[1].Content, "has made its") || m[2].Call != nil || !strings.Contains(m[2].Content, "1 more of the requests") {
		t.Fatalf("%+v", m)
	}
}

// TestARejectedReplyAnswersNoCall leaves a command that still runs its answer when the user rejects a reply that
// other news brought about.
func TestARejectedReplyAnswersNoCall(t *testing.T) {
	a, _ := echoing(t, "")
	a.Session.Add(session.Message{Role: "assistant", Call: &session.Call{ID: "one", Name: "request_command"}})
	a.Session.Share(session.Message{Role: "notice", Content: "another job ended"})
	a.busy, a.decision = true, &draftDecision{reason: "cancel"}
	a.receive(streamMsg{Serial: a.streamSerial, Final: true, Err: context.Canceled})
	if m := a.Session.Messages; len(m) != 3 || !strings.Contains(m[2].Content, "the user rejected your response") || m[2].Call != nil {
		t.Fatalf("%+v", m)
	}
}

// TestAWithdrawnCompactionQuestionAnswersNoCall gives an agent a new task while its command runs and its
// conversation is full.
func TestAWithdrawnCompactionQuestionAnswersNoCall(t *testing.T) {
	a, _ := echoing(t, "")
	c := begin(t, a, conversationSpec{Prompt: "go"})
	c.Session.Messages = []session.Message{{Role: "user", Content: "go"}, {Role: "assistant", Call: &session.Call{ID: "one", Name: "request_command"}}}
	c.held = &question{}
	if _, err := a.sendConversation(c, "do something else", true); err != nil {
		t.Fatal(err)
	}
	if told := answersTo(c.Session, "one"); len(told) != 0 || c.Session.Messages[2].Content != withdrawn {
		t.Fatalf("%+v", c.Session.Messages)
	}
}

// TestAReplyToSomethingSharedMayMakeCalls lets the assistant use a tool in a conversation that was resumed or
// stopped, where what the user shared started the turn and no prompt did. a model that still loads delays the reply.
func TestAReplyToSomethingSharedMayMakeCalls(t *testing.T) {
	record := runner.Record{ID: session.ID(), Status: "completed", Command: "printf x", Output: "x", Started: time.Now(), Finished: time.Now()}
	for name, share := range map[string]func(*App) tea.Cmd{
		"terminal": func(a *App) tea.Cmd {
			a.shells = map[string]*pane{"one": {Name: "shell", Read: "output of the shell"}}
			defer delete(a.shells, "one")
			return a.shareTerminal("one", "")
		},
		"output": func(a *App) tea.Cmd { return a.publishSharedRun(record) },
	} {
		for _, loading := range []bool{false, true} {
			a := pluginFixture(t, gatedTools)
			seen := modelCalls(a, func(string) string { return "noted" })
			a.generation, a.agentStopped, a.loading = "", true, loading
			cmd := share(a)
			if loading {
				a.loading = false
				cmd = a.resumeAfterLoad(true)
			}
			runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
				if err := sent(ctx, seen, ""); err != nil {
					return err
				}
				return settled(ctx, loop, func() bool { return !a.busy })
			})
			makes(a, "work", gatedCalls["work"])
			if a.generation == "" || len(a.jobs.Snapshot()) != 1 {
				t.Fatalf("%s, loading %t: the call was dropped: %q %+v", name, loading, a.notice, a.Session.Messages)
			}
		}
	}
}
