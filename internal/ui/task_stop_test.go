package ui

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/erdajt/wraith/internal/contextual"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/runner"
	"github.com/erdajt/wraith/internal/session"
)

// reply delivers a finished assistant message that asks for one task tool.
func reply(a *App, tool, id string) {
	content := "```wraith-tool\n{\"tool\":\"" + tool + "\",\"id\":\"" + id + "\"}\n```"
	a.receive(streamMsg{Final: true, Chunk: ollama.Response{Done: true, Message: session.Message{Role: "assistant", Content: content}}})
}

// running starts a tracked job outside any agent turn and returns its id.
func running(t *testing.T, a *App, owner string, hidden bool) string {
	t.Helper()
	record := runner.Record{ID: session.ID(), Session: owner, Shell: "/bin/sh", Command: "sleep 30", Agent: true, ShareOutput: !hidden, OutputHidden: hidden, Background: true, Detached: true}
	if err := a.jobs.Start(context.Background(), record, time.Minute); err != nil {
		t.Fatal(err)
	}
	return record.ID
}

// stopCause ends a job as the user and reports who its record says stopped it first.
func stopCause(t *testing.T, a *App, id string) string {
	t.Helper()
	a.jobs.Stop(id, "user")
	a.jobs.Close()
	record, err := a.history().Load(id)
	if err != nil {
		t.Fatal(err)
	}
	return record.StopCause
}

func TestTaskStopEndsARunningCommandAndRepliesWithItsOutcome(t *testing.T) {
	for _, hidden := range []bool{false, true} {
		a := fixture(t)
		seen := requests(a)
		a.generation, a.agentStopped = session.ID(), false
		id := running(t, a, a.Session.ID, hidden)
		a.Session.Messages = append(a.Session.Messages, session.Evidence{ID: id, Kind: "started", Command: "sleep 30", Hidden: hidden}.Message())

		reply(a, "task_stop", id)
		if a.popup != nil || a.proposal != nil {
			t.Fatal("stopping a command asked for approval")
		}
		finishJobs(t, a)

		if len(*seen) != 1 || !strings.Contains((*seen)[0], "background command finished") || !strings.Contains((*seen)[0], "id: "+id) || !strings.Contains((*seen)[0], "status: cancelled\nstopped by: the assistant") {
			t.Fatalf("hidden=%t: the reply was not the stopped command's own outcome: %v", hidden, *seen)
		}
		if a.pendingTool != nil || a.agentReads != 1 || a.agentStopped || len(a.Session.DeliveredRuns) != 1 {
			t.Fatalf("stop left tool state behind: reads %d", a.agentReads)
		}
		if record, err := a.history().Load(id); err != nil || record.Status != "cancelled" || record.StopCause != "model" {
			t.Fatalf("record does not name the assistant: %+v %v", record, err)
		}
	}
}

func TestTaskStopRefusesWhatItMayNotStop(t *testing.T) {
	for _, reason := range []string{"unknown id", "other conversation", "stopped turn"} {
		t.Run(reason, func(t *testing.T) {
			a := fixture(t)
			seen := requests(a)
			a.generation, a.agentStopped = session.ID(), false
			id := session.ID()
			switch reason {
			case "other conversation":
				id = running(t, a, session.ID(), false)
			case "stopped turn":
				id = running(t, a, a.Session.ID, false)
				a.busy = true
				a.stopAgent("user")
			}

			reply(a, "task_stop", id)
			drain(t, a)
			a.syncJobs()
			drain(t, a)

			if reason == "stopped turn" {
				if len(*seen) != 0 || a.pendingTool != nil {
					t.Fatal("a cancelled turn acted on its late reply")
				}
			} else if len(*seen) != 1 || !strings.Contains((*seen)[0], "no running command with this id in this conversation") || a.agentReads != 1 {
				t.Fatalf("refusal was not reported once: %v", *seen)
			}
			if reason != "unknown id" && stopCause(t, a, id) != "user" {
				t.Fatal("the assistant stopped a command it may not stop")
			}
		})
	}
}

// TestTaskStopActsAtOnceAndRepliesWhenTheWorkspaceIsFree stops the command even while a draft holds the reply back.
func TestTaskStopActsAtOnceAndRepliesWhenTheWorkspaceIsFree(t *testing.T) {
	a := fixture(t)
	seen := requests(a)
	a.generation, a.agentStopped = session.ID(), false
	id := running(t, a, a.Session.ID, false)
	a.Prompt.Set("still typing")

	reply(a, "task_stop", id)
	finishJobs(t, a)
	a.syncJobs()
	drain(t, a)
	record, err := a.history().Load(id)
	if err != nil || record.StopCause != "model" || len(*seen) != 0 || a.pendingTool == nil || a.Prompt.String() != "still typing" {
		t.Fatalf("stop waited for the draft, or its reply did not: %+v %v, %d calls", record, err, len(*seen))
	}

	a.Prompt.Set("")
	a.syncJobs()
	drain(t, a)
	a.syncJobs()
	drain(t, a)
	if len(*seen) != 1 || !strings.Contains((*seen)[0], "stopped by: the assistant") || a.pendingTool != nil {
		t.Fatalf("reply did not follow once the prompt was free: %v", *seen)
	}
}

// TestTaskStopRepliesCountAgainstTheToolBudget bounds a model that keeps asking, without ever refusing the stop.
func TestTaskStopRepliesCountAgainstTheToolBudget(t *testing.T) {
	a := fixture(t)
	seen := requests(a)
	a.generation, a.agentStopped = session.ID(), false
	a.agentReads = a.Config.Execution.MaxReads
	id := running(t, a, a.Session.ID, false)

	reply(a, "task_stop", id)
	finishJobs(t, a)
	a.syncJobs()
	drain(t, a)
	last := a.Session.Messages[len(a.Session.Messages)-1]
	if record, err := a.history().Load(id); err != nil || record.StopCause != "model" {
		t.Fatalf("budget refused the stop itself: %+v %v", record, err)
	}
	if len(*seen) != 0 || a.pendingTool != nil || a.agentStopped || !last.Notice() || !strings.Contains(last.Content, "stopped by: the assistant") {
		t.Fatalf("over budget the outcome was not stored without a model call: %d calls", len(*seen))
	}

	reply(a, "task_stop", session.ID())
	drain(t, a)
	last = a.Session.Messages[len(a.Session.Messages)-1]
	if len(*seen) != 0 || a.pendingTool != nil || !strings.Contains(last.Content, "no running command") {
		t.Fatalf("over budget a refusal still called the model: %d calls", len(*seen))
	}
}

// TestTaskStopOfAnAlreadyFinishedCommandRepliesWithItsCompletion covers a command that ended while the model was answering.
func TestTaskStopOfAnAlreadyFinishedCommandRepliesWithItsCompletion(t *testing.T) {
	a := fixture(t)
	seen := requests(a)
	a.generation, a.agentStopped = session.ID(), false
	id := session.ID()
	a.Session.Messages = append(a.Session.Messages, session.Evidence{ID: id, Kind: "started", Command: "make"}.Message())
	a.pendingRuns[id] = runner.Record{ID: id, Session: a.Session.ID, Agent: true, ShareOutput: true, Command: "make", Status: "completed", Finished: time.Now()}

	reply(a, "task_stop", id)
	drain(t, a)
	a.syncJobs()
	drain(t, a)

	if len(*seen) != 1 || !strings.Contains((*seen)[0], "background command finished") || !strings.Contains((*seen)[0], "status: completed") {
		t.Fatalf("the finished command's outcome was not the single reply: %v", *seen)
	}
	for _, message := range a.Session.Messages {
		if strings.Contains(message.Content, "no running command") {
			t.Fatal("a finished command was reported as unknown")
		}
	}
	if len(a.Session.DeliveredRuns) != 1 || a.pendingTool != nil || len(a.pendingRuns) != 0 {
		t.Fatal("stop left state behind")
	}
}

// TestToolReplyCarriesEveryPendingNotice proves a model call never starts with a finished command left unsaid.
func TestToolReplyCarriesEveryPendingNotice(t *testing.T) {
	a := fixture(t)
	a.generation, a.agentStopped = session.ID(), false
	finished := runner.Record{ID: session.ID(), Session: a.Session.ID, Agent: true, ShareOutput: true, Command: "make", Status: "cancelled", StopCause: "user", Finished: time.Now()}
	a.Session.Messages = append(a.Session.Messages, session.Evidence{ID: finished.ID, Kind: "started", Command: "make"}.Message())
	a.pendingRuns[finished.ID] = finished
	calls := 0
	a.Client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
		var body ollama.Request
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			return nil, err
		}
		calls++
		n := len(body.Messages)
		if n < 3 || !strings.Contains(body.Messages[n-2].Content, "no running command") || !strings.Contains(body.Messages[n-1].Content, "stopped by: the user") {
			t.Errorf("request left a finished command unsaid: %+v", body.Messages)
		}
		return response(`{"done":true,"message":{"role":"assistant","content":"noted"}}`), nil
	})

	reply(a, "task_stop", session.ID())
	drain(t, a)
	a.syncJobs()
	drain(t, a)
	if calls != 1 || len(a.pendingRuns) != 0 {
		t.Fatalf("pending notice did not travel with the tool reply: %d calls", calls)
	}
}

// TestNoticesAreStoredWhileAToolReplyWaitsBehindADraft keeps a finished command visible even though the reply is held back.
func TestNoticesAreStoredWhileAToolReplyWaitsBehindADraft(t *testing.T) {
	a := fixture(t)
	seen := requests(a)
	a.generation, a.agentStopped = session.ID(), false
	r := runner.Record{ID: session.ID(), Session: a.Session.ID, Generation: a.generation, Agent: true, ShareOutput: true, Command: "id", Status: "completed", Output: "uid=1000\n", Finished: time.Now()}
	a.pendingRuns[r.ID] = r
	a.Prompt.Set("still typing")
	a.pendingTool = &contextual.ToolRequest{Tool: "task_output", ID: session.ID()}
	a.syncJobs()
	drain(t, a)

	if len(a.Session.Messages) != 1 || !strings.Contains(a.Session.Messages[0].Content, "uid=1000") || a.pendingTool == nil || len(*seen) != 0 || a.Prompt.String() != "still typing" {
		t.Fatalf("notice waited behind the tool reply, or the draft was disturbed: %d messages", len(a.Session.Messages))
	}
}

// TestTaskStopOfACommandThatJustEndedWaitsForItsResult covers a command that ended before the workspace saw it end.
func TestTaskStopOfACommandThatJustEndedWaitsForItsResult(t *testing.T) {
	a := fixture(t)
	seen := requests(a)
	a.generation, a.agentStopped = session.ID(), false
	record := runner.Record{ID: session.ID(), Session: a.Session.ID, Shell: "/bin/sh", Command: "true", Agent: true, ShareOutput: true, Background: true, Detached: true}
	if err := a.jobs.Start(context.Background(), record, time.Minute); err != nil {
		t.Fatal(err)
	}
	a.Session.Messages = append(a.Session.Messages, session.Evidence{ID: record.ID, Kind: "started", Command: "true"}.Message())
	deadline, polling := time.After(3*time.Second), time.NewTicker(time.Millisecond)
	defer polling.Stop()
	for ended := false; !ended; {
		select {
		case <-polling.C:
			for _, job := range a.jobs.Snapshot() {
				ended = !job.Record.Finished.IsZero()
			}
		case <-deadline:
			t.Fatal("command did not end")
		}
	}

	reply(a, "task_stop", record.ID)
	finishJobs(t, a)
	if len(*seen) != 1 || !strings.Contains((*seen)[0], "status: completed") || a.pendingTool != nil {
		t.Fatalf("the ended command's outcome was not the single reply: %v", *seen)
	}
	for _, message := range a.Session.Messages {
		if strings.Contains(message.Content, "no running command") {
			t.Fatal("a command that had just ended was reported as unknown")
		}
	}
}
