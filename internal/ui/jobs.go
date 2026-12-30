package ui

import (
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/runner"
)

// jobRecord finds a live job snapshot or loads its saved command record.
func (a *App) jobRecord(id string) (runner.Record, error) {
	for _, job := range a.jobs.Snapshot() {
		if job.Record.ID == id {
			return job.Record, nil
		}
	}
	return a.history().Load(id)
}

// reconcileJobs queues saved, undelivered command results after restoring a session.
func (a *App) reconcileJobs() {
	records, err := a.history().List()
	if err != nil {
		a.notice = "command reconciliation: " + err.Error()
		return
	}

	for _, record := range records {
		if record.Session != a.Session.ID || record.Finished.IsZero() || slices.Contains(a.Session.DeliveredRuns, record.ID) {
			continue
		}
		if a.capturedJobs[record.ID] != nil || a.pendingRuns[record.ID].ID != "" {
			continue
		}
		if record.Owner != "" {
			a.pendingRuns[record.ID], a.recoveredRuns[record.ID] = record, len(record.Writes) > 0
			continue
		}
		if record.Agent || record.ShareOutput && !record.OutputHidden {
			record, err = a.history().Load(record.ID)
			if err != nil {
				a.notice = "command reconciliation: " + err.Error()
				return
			}
		}
		a.pendingRuns[record.ID] = record
		a.recoveredRuns[record.ID] = true
	}
}

// maxUnsettled bounds the jobs a package may leave unsettled in one conversation: an event carries every one of them.
const maxUnsettled = 64

// unsettled is the jobs of packages that ended in an open conversation and that their package has not settled. one
// whose files are still looked at has not ended yet.
func (a *App) unsettled() []runner.Record {
	records := slices.Collect(maps.Values(a.pendingRuns))
	if a.jobs != nil {
		for _, job := range a.jobs.Snapshot() {
			if _, kept := a.pendingRuns[job.Record.ID]; !kept && !job.Record.Finished.IsZero() {
				records = append(records, job.Record)
			}
		}
	}
	return slices.DeleteFunc(records, func(r runner.Record) bool {
		return r.Owner == "" || a.settledRuns[r.ID] || a.conversationOf(r.Session) == nil || !a.observed(r)
	})
}

// forgetJob settles an ended job of a package nobody is to be told about. it is written down with the next results.
func (a *App) forgetJob(owner, id string) error {
	r, err := a.endedJob(owner, id)
	if err == nil {
		a.settledRuns[r.ID] = true
	}
	return err
}

// endedJob finds an ended job its package has not settled.
func (a *App) endedJob(owner, id string) (runner.Record, error) {
	for _, r := range a.unsettled() {
		if r.ID == id && r.Owner == owner {
			return r, nil
		}
	}
	return runner.Record{}, missing("no ended job of " + owner + " with this id waits in an open conversation")
}

// unheard reports whether a job of this conversation has ended and its package is there to say how, but has not.
func (a *App) unheard() bool {
	for id, r := range a.pendingRuns {
		if r.Session == a.Session.ID && r.Owner != "" && !a.settledRuns[id] && a.plugins != nil && a.plugins.Surfaces().Loaded(r.Owner) {
			return true
		}
	}
	return false
}

// stopJobsOf ends what a call that is given up has started.
func (a *App) stopJobsOf(call *toolCall, cause string) {
	if call == nil || call.early {
		return
	}
	for _, id := range call.jobs {
		a.jobs.Stop(id, cause)
	}
}

// settledBy finds the job whose end a reply tells: one of the tool's own package, in this conversation.
func (a *App) settledBy(result toolReplyMsg) (runner.Record, bool) {
	if result.job == "" {
		return runner.Record{}, false
	}
	r, err := a.endedJob(plugin.PackageOf(result.call.prepared.definition.Owner), result.job)
	return r, err == nil && r.Session == a.Session.ID
}

// answerMeanwhile keeps the answer a call gets if its turn goes on before its job has ended.
func (a *App) answerMeanwhile(invocation string, answer plugin.Meanwhile) {
	if call := a.callBy(invocation); call != nil {
		call.meanwhile, call.since = answer, time.Now()
	}
}

// goesOn reports whether the turn can go on without the answer of a call, because a job of it carries the work on.
func (call *toolCall) goesOn() bool {
	return call != nil && len(call.jobs) > 0 && (call.early || call.result == nil)
}

// goOn answers a call whose job still runs or has yet to be told of, so that its turn can go on, and reports whether it
// did. the job goes on by itself, and a later reply of the tool is not listened to.
func (a *App) goOn(call *toolCall) bool {
	if !call.goesOn() || call.early {
		return false
	}
	answer := toolResult{text: "the call goes on as job " + strings.Join(call.jobs, ", ") + ". its answer is not here yet.", summary: "goes on in the background"}
	if call.meanwhile.Text != "" {
		answer = toolResult{text: call.meanwhile.Text, summary: call.meanwhile.Summary, row: call.meanwhile.Row}
	}
	reply := call.reply(answer)
	reply.change = nil
	call.early, call.result = true, &reply
	call.cancel()
	return true
}

// waitedEnough reports whether the turn has to go on without the answer of a call: its time is over, or the user has
// something to say.
func (a *App) waitedEnough(call *toolCall) bool {
	after := time.Duration(call.meanwhile.AfterMS) * time.Millisecond
	return after > 0 && time.Since(call.since) >= after || len(a.queued) > 0 && !a.queuedDraft
}
