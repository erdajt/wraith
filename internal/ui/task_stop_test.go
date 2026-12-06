package ui

import (
	"context"
	"strings"
	"testing"
	"time"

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
