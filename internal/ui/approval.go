package ui

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/runner"
	"github.com/erdajt/wraith/internal/session"
)

// approvalAction dispatches an explicit command decision, including hidden-output execution.
func (a *App) approvalAction(action string) tea.Cmd {
	if a.proposal == nil {
		return nil
	}

	if a.proposal.Extension != nil {
		return a.extensionAction(action)
	}

	switch action {
	case "run":
		return a.runApproved()
	case "run-hidden":
		a.proposal.HideOutput = true
		return a.runApproved()
	case "edit":
		return a.editRequest("run", "sh", a.editable(a.proposal))
	case "view":
		reason, _ := a.proposal.Variables.Expand(a.proposal.Reason)
		var review strings.Builder
		fmt.Fprintf(&review, "%s\n\nreason: %s\ndirectory: %s\nshell: %s\ntimeout: %s\nbackground: %t\nnotify on completion: %t\n\nenvironment (frozen):\n", a.proposal.Resolved, reason, a.proposal.launch.Directory, a.proposal.launch.Shell, a.proposal.timeout, a.proposal.Background, a.proposal.launch.Notify)
		for _, entry := range a.proposal.launch.Environment {
			review.WriteString(strconv.Quote(entry) + "\n")
		}
		a.showPreview("command-preview", "full command", review.String())
		a.popup.Hints = "esc returns to approval"
	case "modify":
		a.openModification()
	case "cancel":
		a.declineCommand()
	}
	return nil
}

// editRequest reopens the request when the editor cannot open, so it never loses its dialog.
func (a *App) editRequest(kind, language, text string) tea.Cmd {
	cmd := a.edit(kind, language, text, -1)
	if a.editing || a.proposal == nil {
		return cmd
	}
	why := a.notice
	cmd = a.approve(*a.proposal)
	a.notice = why
	return cmd
}

// declineCommand records denial and stops the requesting agent turn when applicable.
// the notice names what was declined, so both readers know which request it was.
func (a *App) declineCommand() {
	what := "the request"
	if p := a.proposal; p != nil && p.Extension != nil {
		what = "the " + p.Extension.Definition.Name + " tool call"
	} else if p != nil && p.Command != "" {
		what = "the command " + a.Variables.Redact(strings.Join(strings.Fields(p.Command), " "))
	}
	a.turnDown("the user declined "+what+"; it was not executed.", "you declined "+what, "command declined")
}

// turnDown ends a request without running it and tells the model why, in the words of whoever refused it.
// shown is what the row says to the user, status what the status line says.
func (a *App) turnDown(why, shown, status string) {
	if p := a.proposal; p != nil && p.settle != nil {
		a.notice = status
		p.settle(decision{Verdict: "stop", Text: why, Shown: shown, Asked: true, status: status}, nil)
		return
	}
	if a.policyCancel != nil {
		a.policyCancel()
		a.policyCancel = nil
	}
	if a.proposal != nil && a.proposal.Continue {
		a.stopAgent("decline")
		a.Session.Add(session.Message{Role: "notice", Content: why, Shown: shown})
		a.persist(status)
		return
	}

	a.proposal = nil
	a.notice = status
}

// stopAgent clears pending actions and stops the commands the current turn still waits on; cause names who ended them.
// a job already in the background keeps running: it ends when it is stopped by name.
func (a *App) stopAgent(cause string) {
	a.cancelAdmission()
	if a.decision != nil {
		a.decision.revising = false
	}
	stopped := a.taken()
	a.queueSaid()
	var end session.Message
	if stopped != nil && cause != "decline" {
		end, _ = a.unfinished("the turn was stopped", "the turn was stopped")
		if call := stopped.made; call != nil && len(call.jobs) == 1 && !call.early {
			reply := a.replyOf(stopped.Call, "the turn was stopped before its job ended")
			reply.ID = call.jobs[0]
			end = reply.Message()
		}
	}
	if stopped != nil && stopped.gating.answer != nil && stopped.gating.answer.refuses() {
		end = session.Message{Content: a.Variables.Redact(stopped.gating.answer.Text), Shown: a.Variables.Redact(stopped.gating.answer.Shown)}
	}
	if stopped != nil {
		a.stopJobsOf(stopped.made, cause)
	}
	a.cancelCall()
	a.dropRequest()
	a.dropHeld()

	a.streamStopped = true
	a.endDrafts("cancelled", a.partial.Content)
	a.modelWait = ""
	a.passCall()
	if end.Content != "" {
		end.Role, end.Call = "notice", &session.Call{ID: stopped.ID, Name: stopped.Name}
		a.Session.Add(end)
		a.persist(a.notice)
	}
	switch cause {
	case "decline":
		a.dropWaiting("the one before them was declined")
	case "gate":
		a.dropWaiting("the one before them was refused")
	case "user":
		a.dropWaiting("the user stopped the turn")
	default:
		a.dropWaiting("the turn was stopped")
	}
	a.dropNotes()
	a.agentStopped = true
	a.pendingAgent = false
	if a.jobs != nil {
		a.jobs.CancelTurn(a.Session.ID, a.generation, cause, a.waitsOn)
	}
}

// interrupt ends what the assistant's turn is doing, for the user. with nothing in flight it changes nothing,
// so a stray cancel does not keep the completion of a job still running from reaching the assistant.
func (a *App) interrupt() {
	engaged := a.admission != nil || a.busy || a.proposal != nil || a.held != nil || a.taken() != nil || a.pendingAgent || a.policyCancel != nil
	if !engaged && a.awaitsCommand() {
		engaged = true
		a.notice = "cancelled"
	}
	if engaged {
		a.stopAgent("user")
	}
}

// awaitsCommand reports whether the turn waits on a command, or has yet to go on from the result of one that ended.
func (a *App) awaitsCommand() bool {
	if a.owed() {
		return true
	}
	continues := func(r runner.Record) bool {
		return !a.agentStopped && r.Session == a.Session.ID && r.Generation == a.generation && r.Status != "cancelled"
	}
	for id, r := range a.pendingRuns {
		if continues(r) && r.Owner == "" && !r.Notify && (r.Agent || r.ShareOutput && !r.OutputHidden) && !receipted(a.Session.Messages, id) {
			return true
		}
	}
	if a.jobs == nil {
		return false
	}
	return slices.ContainsFunc(a.jobs.Snapshot(), func(job runner.Job) bool {
		_, waited := a.awaited[job.Record.ID]
		running := job.Record.Session == a.Session.ID && job.Record.Finished.IsZero() && (a.waitsOn(job.Record.ID) || !a.agentStopped)
		return waited && (running || continues(job.Record))
	})
}

// unanswered records why a request the assistant made got no result, so that neither the user nor the
// model is left with a request that went nowhere. reason is what the model reads, shown what the row says to the
// user where the reason is not worded for them, and status what the status line says about it.
func (a *App) unanswered(reason, shown, status string) {
	a.Session.Add(session.Message{Role: "notice", Content: reason, Shown: shown})
	a.persist(status)
}

// news tells the model something that answers no call of its own.
func (a *App) news(text, shown, status string) {
	a.Session.Share(session.Message{Role: "notice", Content: text, Shown: shown})
	a.persist(status)
}

// outOfCalls reports a turn that has made every tool call it may make without the user deciding on it. there is no
// limit while calls are put to the user: they follow the work and end the turn by declining a request.
func (a *App) outOfCalls() bool {
	limit := a.Config.Execution.ToolCalls
	return limit > 0 && !a.followed() && a.toolCalls >= limit
}

// refuseCall ends a turn that is out of calls and says so in the conversation. a prompt, /retry or a background
// job that finishes starts a new count, so the turn is not stopped for good.
func (a *App) refuseCall(what string) {
	limit := a.Config.Execution.ToolCalls
	a.unanswered(fmt.Sprintf("the %s was not made: this turn has made its %d tool calls and ends here. it continues when the user sends a prompt or a background job finishes.", what, limit),
		fmt.Sprintf("the %s did not run: this turn has made its %d tool calls · send a prompt to go on", what, limit), "tool call limit reached · the assistant continues when a job finishes or you send a prompt")
	a.dropWaiting("this turn has made its tool calls")
}

// setAside ends a request of the assistant's that the user's own command takes the place of, and says so:
// one request is pending at a time, and what the user runs by hand comes first.
func (a *App) setAside() {
	if a.proposal == nil || !a.proposal.Continue {
		return
	}
	if a.proposal.call != nil {
		a.passCall()
	}
	a.dropRequest()
	a.unanswered("the last request was not run: the user ran a command of their own before deciding on it.", "the last request was not run: you ran a command of your own first", a.notice)
}
