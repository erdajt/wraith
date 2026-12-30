package ui

import (
	"context"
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

// endedCommand is a turn whose call waits for its job, which has just ended uncollected.
func endedCommand(t *testing.T) (a *App, seen <-chan string, call string) {
	t.Helper()
	a, seen = working(t)
	quiet(a)
	cmd, call := makes(a, "work", `{"command":"printf evidence"}`)
	plays(t, a, cmd, "the job", func() bool { return len(a.jobs.Snapshot()) == 1 && a.made().goesOn() })
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if _, err := finished(ctx, a, a.jobs.Snapshot()[0].Record.ID); err != nil {
		t.Fatal(err)
	}
	return a, seen, call
}

// TestCancelAfterTheCommandEndedStopsTheAssistant cancels between the end of a command and the assistant's answer to it.
func TestCancelAfterTheCommandEndedStopsTheAssistant(t *testing.T) {
	for _, moment := range []string{"uncollected", "menu", "not cancelled"} {
		t.Run(moment, func(t *testing.T) {
			a, seen, call := endedCommand(t)
			job := a.jobs.Snapshot()[0].Record.ID
			if moment == "menu" {
				a.popup = &menu{Kind: "history"}
				pump(t, a, "the answer of the call", func() bool { return a.made().result != nil })
			}

			want := 1
			if moment != "not cancelled" {
				want = 0
				perform(a, presses(a, "ctrl+c"))
				if !a.agentStopped || a.notice != "cancelled" {
					t.Fatalf("cancel was ignored: %q", a.notice)
				}
			}
			a.popup = nil
			pump(t, a, "the end", func() bool {
				return len(answersTo(a.Session, call)) == 1 && len(a.jobs.Snapshot()) == 0 && len(seen) == want && !a.busy
			})
			a.Update(tick(time.Now()))
			drain(t, a)

			if record, err := a.history().Load(job); err != nil || record.Status != "completed" || len(answersTo(a.Session, call)) != 1 || len(seen) != want {
				t.Fatalf("%d requests, want %d: %+v, %v", len(seen), want, record, err)
			}
		})
	}
}

// TestCancelStopsATurnThatIsOwedAnAnswer before the model is asked to go on from a result.
func TestCancelStopsATurnThatIsOwedAnAnswer(t *testing.T) {
	a, seen := working(t)
	a.generation, a.agentStopped = session.ID(), false
	a.owe()
	perform(a, presses(a, "ctrl+c"))
	a.Update(tick(time.Now()))
	if drain(t, a); !a.agentStopped || a.notice != "cancelled" || len(seen) != 0 {
		t.Fatalf("stopped %v, %q, %d requests", a.agentStopped, a.notice, len(seen))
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
	a, _, _ := endedCommand(t)
	root := a.root()
	agent := &conversation{Session: session.New("agent"), Client: root.Client, agentStopped: true, ended: true}
	agent.Session.Parent = root.Session.ID
	a.show(agent)
	a.runCommand("/cancel")
	if !root.agentStopped || a.shown != agent || agent.notice != "cancelled" {
		t.Fatalf("the cancel did not stop the main turn and say so: %q", agent.notice)
	}
}
