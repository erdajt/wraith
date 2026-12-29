package ui

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/runner"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/terminal"
)

func TestCancelInvalidatesPendingApproval(t *testing.T) {
	for _, action := range []string{"approval", "view", "modify", "command"} {
		t.Run(action, func(t *testing.T) {
			a := fixture(t)
			a.approve(proposal{Command: "printf cancelled", Continue: true})

			if action == "view" || action == "modify" {
				a.approvalAction(action)
			}

			if action == "command" {
				a.runCommand("cancel")
			} else {
				a.key(tea.KeyMsg{Type: tea.KeyCtrlC})
			}

			if a.proposal != nil || a.popup != nil || !a.agentStopped {
				t.Fatal("cancel left an actionable approval")
			}

			a.runApproved()

			if len(a.jobs.Snapshot()) != 0 {
				t.Fatal("cancelled approval launched")
			}
		})
	}
}

func TestCancelReachesActiveOperationFromOutputPopup(t *testing.T) {
	a := fixture(t)
	cancelled := false
	a.busy = true
	a.cancel = func() { cancelled = true }
	a.popup = &menu{Kind: "output"}
	a.key(tea.KeyMsg{Type: tea.KeyCtrlC})

	if !cancelled || !a.agentStopped {
		t.Fatal("output popup swallowed cancellation")
	}

	if a.popup == nil {
		t.Fatal("cancel discarded output inspection")
	}
}

func TestCancelInScratchShellDoesNotStopAgent(t *testing.T) {
	a := fixture(t)
	shellFixture(a, "scratch", terminal.NewScreen(20, 6, 0))
	a.agentStopped = false
	a.key(tea.KeyMsg{Type: tea.KeyCtrlC})

	if a.agentStopped {
		t.Fatal("shell interrupt cancelled agent turn")
	}
}

// endedCommand runs a command the assistant asked for and waits on, and returns once it has ended uncollected.
func endedCommand(t *testing.T, command string) (*App, <-chan string, string) {
	t.Helper()
	a := fixture(t)
	a.Directory, a.Config.Execution.Mode, a.Config.Titles = t.TempDir(), "manual", false
	a.Config.Terminal.Directory, a.Session.Directory = a.Directory, a.Directory
	a.Config = a.Config.WithModelContext(a.Session.Model, 1<<17)
	a.Client = a.providerClient(a.Config)

	request, err := json.Marshal(map[string]string{"command": command, "reason": "check"})
	if err != nil {
		t.Fatal(err)
	}
	asked := false
	seen := modelCalls(a, func(string) string {
		if asked {
			return "continued"
		}
		asked = true
		return "```wraith-run\n" + string(request) + "\n```"
	})
	a.Prompt.Set("run it")
	a.submit()
	pump(t, a, "the approval", func() bool { return a.popup != nil && a.popup.Kind == "approval" })
	<-seen

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	a.runApproved()
	for a.historyWork != nil {
		ready, err := captureReady(ctx, a)
		if err != nil {
			t.Fatal(err)
		}
		a.finishHistory(ready)
	}
	jobs := a.jobs.Snapshot()
	if len(jobs) != 1 {
		t.Fatal("the command did not start: " + a.notice)
	}
	id := jobs[0].Record.ID
	if _, err := finished(ctx, a, id); err != nil {
		t.Fatal(err)
	}
	if _, waited := a.awaited[id]; !waited {
		t.Fatal("the assistant does not wait on its command")
	}
	return a, seen, id
}

// TestCancelAfterTheCommandEndedStopsTheAssistant cancels between the end of a command and the assistant's answer to it.
func TestCancelAfterTheCommandEndedStopsTheAssistant(t *testing.T) {
	for _, moment := range []string{"uncollected", "saving", "menu", "owed", "not cancelled"} {
		t.Run(moment, func(t *testing.T) {
			command := "printf evidence"
			if moment == "saving" {
				command = "printf evidence > notes.txt"
			}
			a, seen, id := endedCommand(t, command)
			reached := true
			switch moment {
			case "saving":
				a.advanceHistory()
				reached = a.historyWork != nil && a.capturedJobs[id] != nil
			case "menu":
				a.popup = &menu{Kind: "history"}
				a.syncJobs()
				reached = a.pendingRuns[id].ID != ""
			case "owed":
				a.drainJobs()
				a.storeDeliveries()
				reached = a.owed()
			}
			if !reached {
				t.Fatal("the command is not at the moment to cancel")
			}

			want := 1
			if moment != "not cancelled" {
				want = 0
				a.key(tea.KeyMsg{Type: tea.KeyCtrlC})
				if !a.agentStopped || a.notice != "cancelled" {
					t.Fatalf("cancel was ignored: %q", a.notice)
				}
			}
			a.popup = nil
			pump(t, a, "the stored result", func() bool { return len(a.Session.DeliveredRuns) == 1 })
			a.Update(tick(time.Now()))
			drain(t, a)

			record, err := a.history().Load(id)
			if err != nil || record.Status != "completed" || len(a.Session.DeliveredRuns) != 1 {
				t.Fatalf("the result was not kept once: %+v, %v", record, err)
			}
			if len(seen) != want {
				t.Fatalf("the assistant answered %d times, want %d", len(seen), want)
			}
		})
	}
}

// TestStrayCancelLeavesOtherResultsAlone keeps a cancel from ending a turn over a result it does not wait for.
func TestStrayCancelLeavesOtherResultsAlone(t *testing.T) {
	for _, kind := range []string{"notifying", "receipted", "unshared", "cancelled", "older turn"} {
		t.Run(kind, func(t *testing.T) {
			a := fixture(t)
			a.generation, a.agentStopped = session.ID(), false
			r := runner.Record{ID: session.ID(), Session: a.Session.ID, Generation: a.generation, Agent: true, ShareOutput: true, Status: "completed", Finished: time.Now()}
			switch kind {
			case "notifying":
				r.Notify = true
			case "receipted":
				a.Session.Messages = append(a.Session.Messages, a.receipt(r))
			case "unshared":
				r.Agent, r.ShareOutput = false, false
			case "cancelled":
				r.Status = "cancelled"
			case "older turn":
				r.Generation = session.ID()
			}
			a.pendingRuns[r.ID] = r
			a.cancelInput()
			if a.agentStopped {
				t.Fatal("a stray cancel stopped the turn")
			}
		})
	}
}

// TestCancelBesideAFinishedAgentSaysSo cancels the main turn from a finished agent's screen, where only the notice shows it.
func TestCancelBesideAFinishedAgentSaysSo(t *testing.T) {
	a, _, _ := endedCommand(t, "printf evidence")
	root := a.root()
	agent := &conversation{Session: session.New("agent"), Client: root.Client, agentStopped: true, ended: true}
	agent.Session.Parent = root.Session.ID
	a.show(agent)
	a.runCommand("/cancel")
	if !root.agentStopped || a.shown != agent || agent.notice != "cancelled" {
		t.Fatalf("the cancel did not stop the main turn and say so: %q", agent.notice)
	}
}
