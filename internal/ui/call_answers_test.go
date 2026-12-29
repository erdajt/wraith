package ui

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/runner"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/variables"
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

// waiting starts a command the assistant asked for that runs until release is called, and returns the id of its call.
func waiting(t *testing.T, a *App) (id string, release func()) {
	t.Helper()
	gate := filepath.Join(t.TempDir(), "go")
	arguments, err := json.Marshal(map[string]string{"command": "until [ -e " + gate + " ]; do sleep 0.01; done; printf own", "reason": "test"})
	if err != nil {
		t.Fatal(err)
	}
	_, id = makes(a, "request_command", string(arguments))
	a.approvalAction("run")
	if len(a.jobs.Snapshot()) != 1 || a.taken() != nil {
		t.Fatalf("the command does not run: %q", a.notice)
	}
	return id, func() {
		if err := os.WriteFile(gate, nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
}

// TestACallIsAnsweredByItsOwnJob keeps whatever happens while a command runs from taking the place of its answer,
// and starts nothing a second time.
func TestACallIsAnsweredByItsOwnJob(t *testing.T) {
	for name, meanwhile := range map[string]func(*App) tea.Cmd{
		"older job": func(a *App) tea.Cmd {
			older := runner.Record{ID: session.ID(), Session: a.Session.ID, Generation: a.generation, Status: "completed", Command: "printf older", Agent: true, ShareOutput: true, Output: "older", Started: time.Now().Add(-time.Hour), Finished: time.Now()}
			a.pendingRuns[older.ID] = older
			return nil
		},
		"private value": func(a *App) tea.Cmd {
			a.Variables = variables.NewSnapshot([]variables.Entry{{Name: "TARGET", Value: "new.example"}}, nil)
			return nil
		},
		"edited file": func(a *App) tea.Cmd {
			return a.publishCapturedEditor(&historyOperation{file: &fileCaptureWork{change: fileChange{target: "notes.txt"}}})
		},
		"ctrl+b":        func(a *App) tea.Cmd { return a.backgroundWaited() },
		"queued prompt": func(a *App) tea.Cmd { a.queued = []string{"and then?"}; return nil },
	} {
		t.Run(name, func(t *testing.T) {
			a, seen := approvalApp(t, "")
			id, release := waiting(t, a)
			job := a.jobs.Snapshot()[0].Record.ID
			early := name != "private value" && name != "edited file"
			cmd := tea.Batch(meanwhile(a), a.advance())
			runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
				if early {
					if err := settled(ctx, loop, func() bool { return len(answersTo(a.Session, id)) == 1 }); err != nil {
						return err
					}
				}
				release()
				return settled(ctx, loop, func() bool {
					_, waited := a.awaited[job]
					return !waited && !a.busy && len(a.jobs.Snapshot()) == 0 && len(a.pendingRuns) == 0 && a.admission == nil
				})
			})
			told := answersTo(a.Session, id)
			if len(told) != 1 || told[0].Evidence == nil || told[0].Evidence.ID != job {
				t.Fatalf("the call is not answered once by its own job: %+v", told)
			}
			if receipt := told[0].Evidence.Kind == "started"; receipt != early {
				t.Fatalf("the call is answered at the wrong moment: %+v", told[0])
			}
			if record, err := a.history().Load(job); err != nil || record.CallID != id {
				t.Fatalf("the record does not name its call: %v", err)
			}
			if a.popup != nil || a.proposal != nil || len(seen) == 0 {
				t.Fatalf("the turn did not go on: %q", a.notice)
			}
		})
	}
}

// TestACommandWhoseOutputIsNotSharedStillAnswersItsCall says that it was approved and nothing of what came of it, starts no
// model call, and gives the output as news once the user shares it.
func TestACommandWhoseOutputIsNotSharedStillAnswersItsCall(t *testing.T) {
	a, seen := approvalApp(t, "")
	a.Config.Execution.Mode = "blocks"
	_, id := makes(a, "request_command", `{"command":"printf withheld; exit 3","reason":"test"}`)
	a.openHeld(true)
	a.approvalAction("run")
	job := a.jobs.Snapshot()[0].Record.ID
	a.popup = nil
	runWorkspace(t, a, nil, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		return settled(ctx, loop, func() bool { return len(answersTo(a.Session, id)) == 1 })
	})
	told := answersTo(a.Session, id)[0]
	if strings.Contains(told.Content, "withheld") || strings.Contains(told.Content, "3") || told.Evidence != nil || len(seen) != 0 || a.busy {
		t.Fatalf("the answer gives away what the user did not share: %+v", told)
	}

	record, err := a.history().Load(job)
	if err != nil {
		t.Fatal(err)
	}
	a.publishSharedRun(record)
	last := a.Session.Messages[len(a.Session.Messages)-1]
	if last.Evidence == nil || last.Call != nil || !strings.Contains(last.Content, "withheld") || len(answersTo(a.Session, id)) != 1 {
		t.Fatalf("the shared output is not news: %+v", last)
	}
	a.cancel()
	drain(t, a)
}

// TestOutputSharedBeforeItIsDeliveredAnswersTheCall gives the call the output itself when the user is quicker.
func TestOutputSharedBeforeItIsDeliveredAnswersTheCall(t *testing.T) {
	a, _ := approvalApp(t, "")
	a.Config.Execution.Mode = "blocks"
	_, id := makes(a, "request_command", `{"command":"printf quick","reason":"test"}`)
	a.openHeld(true)
	a.approvalAction("run")
	for a.jobs.Snapshot()[0].Record.Finished.IsZero() {
		time.Sleep(time.Millisecond)
	}
	a.publishSharedRun(a.jobs.Snapshot()[0].Record)
	if told := answersTo(a.Session, id); len(told) != 1 || !strings.Contains(told[0].Content, "quick") {
		t.Fatalf("%+v", told)
	}
	a.cancel()
	drain(t, a)
}

// TestTheLimitAnswersTheCallItStops keeps the word about the calls behind it from taking its place.
func TestTheLimitAnswersTheCallItStops(t *testing.T) {
	a, _ := approvalApp(t, "")
	a.Config.Execution.Mode = "auto"
	a.toolCalls = a.Config.Execution.ToolCalls
	answer := said("looking")
	for range 2 {
		answer.Calls = append(answer.Calls, session.Call{Name: "request_command", Arguments: json.RawMessage(askedCalls["request_command"])})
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
	a, _ := approvalApp(t, "")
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
	a, _ := approvalApp(t, "")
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
			a := pluginFixture(t, echoExtension)
			a.Config.Execution.Mode = "manual"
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
			makes(a, "inspect", askedCalls["inspect"])
			if a.generation == "" || a.proposal == nil || a.proposal.Extension == nil {
				t.Fatalf("%s, loading %t: the call was dropped: %q %+v", name, loading, a.notice, a.Session.Messages)
			}
		}
	}
}
