package ui

import (
	"fmt"
	"slices"

	"github.com/erdajt/wraith/internal/runner"
	"github.com/erdajt/wraith/internal/session"
)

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
	if cause == "decline" {
		a.declined = a.generation
	}
	if a.jobs != nil {
		a.jobs.CancelTurn(a.Session.ID, a.generation, cause, a.waitsOn)
	}
}

// interrupt ends what the assistant's turn is doing, for the user. with nothing in flight it changes nothing,
// so a stray cancel does not keep the completion of a job still running from reaching the assistant.
func (a *App) interrupt() {
	engaged := a.admission != nil || a.busy || a.held != nil || a.taken() != nil || a.pendingAgent
	if a.made() != nil || !engaged && a.awaitsCommand() {
		engaged = true
		a.notice = "cancelled"
	}
	if engaged {
		a.stopAgent("user")
		a.userStopped = a.generation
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
