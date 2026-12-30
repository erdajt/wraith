package ui

import (
	"cmp"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/contextual"
	"github.com/erdajt/wraith/internal/modeltool"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/provider"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/variables"
)

// runCall takes the call the assistant asked for one step further: to its gates, and once they allowed it to its
// start. a compaction that is due comes before anybody decides on a command, since its output has to fit, and is asked
// about once. a tool answered in place starts when the context has room. a command of the user's own that waits to be
// decided on goes first.
// nothing is asked about a call or started for it while nothing may be sent: a check may be what is missing.
// the call never waits for a selection or a menu; the room shrinks when the provider counts more than the estimate.
func (a *App) runCall() tea.Cmd {
	if a.admission != nil {
		return nil
	}
	if a.agentStopped {
		a.passCall()
		return nil
	}
	a.reconcileCall()
	call := a.taken()
	if call == nil || a.historyWork != nil {
		return nil
	}
	if call.made != nil {
		if a.waitedEnough(call.made) {
			a.goOn(call.made)
		}
		if call.made.result != nil && a.canContinue() {
			return a.finishCall(*call.made.result)
		}
		return nil
	}
	if a.busy || a.withheld() != "" {
		return nil
	}

	t := a.toolOf(call.Name)
	if call.gating.asking == nil && call.gating.launch == nil && a.outOfCalls() {
		if !a.canContinue() {
			return nil
		}
		a.passCall()
		a.refuseCall(cmp.Or(t.label, "call to "+call.Name))
		return nil
	}
	if p := a.proposal; p != nil && p.call != call {
		return nil
	}
	if definition, _ := a.packageTool(call.Name); (call.Name == contextual.CommandTool || definition.Long) && !call.gating.fitted {
		call.gating.fitted = true
		if cmd := a.settleContext(); a.busy {
			return cmd
		}
	}
	if a.held != nil && a.held.owner == "compaction" || a.popup.asks("compaction") {
		return nil
	}
	gated := a.gated(call)
	if t.run != nil && (!gated || call.gating.began == nil && call.gating.answer == nil) {
		var err error
		if call.room, err = a.replyRoom(); err != nil {
			a.notice = err.Error()
			return nil
		}
		if call.room < 256 {
			if !a.canContinue() {
				return nil
			}
			return a.deferCall()
		}
	}
	if gated {
		return a.askGates(call)
	}
	if t.run == nil {
		if call.gating.launch == nil && !a.canContinue() {
			return nil
		}
		return a.startCall(call)
	}

	return a.makeCall(call, call.room, t.run)
}

// replyRoom is how many bytes the conversation has room for in the reply of a call.
func (a *App) replyRoom() (int, error) {
	used, err := a.chatBudget(a.Session)
	var overflow *provider.ContextError
	if err != nil && !errors.As(err, &overflow) {
		return 0, err
	}
	remaining := a.contextLimit() - a.reserve() - 128 - used
	available := min(a.Config.Execution.OutputContext, max(0, remaining-256))
	if usage := a.Session.Usage; usage.InputEstimate > 0 && usage.Prompt > usage.InputEstimate {
		available = int(float64(available) * float64(usage.InputEstimate) / float64(usage.Prompt))
	}
	return min(a.Config.Execution.OutputContext, available*3), nil
}

// runSettings are the private values and the settings a request runs with, read once.
type runSettings struct {
	variables        variables.Snapshot
	directory, shell string
	environment      []string
	timeout          time.Duration
}

// runSettings reads what a request that is prepared now runs with.
func (a *App) runSettings() (runSettings, error) {
	if err := a.refreshVariables(); err != nil {
		return runSettings{variables: a.Variables}, err
	}
	a.provided.fresh = false
	timeout, err := time.ParseDuration(a.Config.Execution.CommandTimeout)
	return runSettings{
		variables: a.Variables, directory: resolved(a.runDirectory()), shell: a.Config.Shell[0],
		environment: append(os.Environ(), a.Variables.Environment()...), timeout: timeout,
	}, err
}

// preparedCall is what a call runs with: its tool, its settings and its arguments with the private values in them,
// taken once before the gates are asked, so what they allowed is what runs.
type preparedCall struct {
	runSettings
	runtime    *plugin.Runtime
	definition plugin.ToolDefinition
	schema     *modeltool.Schema
	arguments  json.RawMessage
	details    *callDetails
	change     *fileChange
	state      json.RawMessage
	err        error
}

// preparedNow reports whether a call is prepared with the tools and private values there are now.
func (a *App) preparedNow(call *pendingCall) bool {
	p := call.prepared
	if p == nil || p.runtime != a.plugins || !p.variables.Equal(a.Variables) || a.pluginManifest.Standins != nil && a.provided.stale {
		return false
	}
	return p.definition.Name == "" || slices.ContainsFunc(a.plugins.Manifest().Tools, func(d plugin.ToolDefinition) bool { return reflect.DeepEqual(d, p.definition) })
}

// prepareCall lets the tool of a call check it and fill in its private values.
func (a *App) prepareCall(call *pendingCall) {
	settings, err := a.runSettings()
	p := &preparedCall{runtime: a.plugins, runSettings: settings, err: err}
	call.prepared = p
	if err != nil {
		return
	}
	p.err = a.toolOf(call.Name).prepare(call, p)
}

// replyOf is the row and the reply of a call to a tool, or why it could not be made.
func (a *App) replyOf(call session.Call, failure string) session.Evidence {
	return session.Evidence{Kind: "reply", Tool: call.Name, Command: call.Name + " " + a.Variables.Redact(string(call.Arguments)), Error: failure}
}

// replyCut ends a reply the conversation had no room to hold whole.
const replyCut = "\n[reply cut: the conversation has no room for the rest]"

// cutReply shortens a reply to a number of bytes and says that it did.
func cutReply(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	end := max(0, limit)
	for end > 0 && !utf8.RuneStart(text[end]) {
		end--
	}
	return text[:end] + replyCut
}

// maxHeadline is how long the line may be that names a call on its row, in characters.
const maxHeadline = 200

// rowKept bounds the detail that is saved with a row.
const rowKept = 64 << 10

// hideRow hides the private values in what a package shows on a row, and only then cuts it.
func (a *App) hideRow(e *session.Evidence) {
	if e.Detail = a.Variables.Redact(e.Detail); len(e.Detail) > rowKept {
		kept := strings.ToValidUTF8(e.Detail[:rowKept], "")
		if end := strings.LastIndexByte(kept, '\n'); end > 0 {
			kept = kept[:end]
		}
		e.Detail = kept + "\n… the rest is not kept"
	}
	facts := make([]string, 0, len(e.Facts))
	for _, fact := range e.Facts[:min(len(e.Facts), plugin.MaxFacts)] {
		fact := []rune(strings.Join(strings.Fields(a.Variables.Redact(fact)), " "))
		facts = append(facts, string(fact[:min(len(fact), maxHeadline)]))
	}
	e.Facts = facts
}

// unrecorded says in the status line that a file was changed although the reply that says so could not be kept.
func (a *App) unrecorded(result toolReplyMsg) {
	if c := result.change; c != nil && c.settled {
		if c.uncertain {
			a.notice += " · " + a.pathShown(c.target) + " was replaced and has no row · inspect the file before retrying"
			return
		}
		a.notice += " · " + a.pathShown(c.target) + " was changed and has no row · /undo takes it back"
	}
}

// finishCall stores the reply of a call that is still the conversation's, then calls the model. the call is not
// made again: a reply with no room waits for compaction and is shortened if it still does not fit. a change to a
// file the call proposes is written at once when every hook let it through, and only once. every hook has passed the
// reply before any of it is kept. the reply is redacted whole before it is cut, so no cut leaves part of a value; a
// job the call ended gets its notice above it, and one whose end the reply tells is settled in the same save. the row
// of a single job that goes on gives way to the one that says how it ended. a call the user was asked about does not
// count toward those a turn may make unasked. the turn waits for the user when every call of the answer says that it
// may.
func (a *App) finishCall(result toolReplyMsg) tea.Cmd {
	a.reconcileCall()
	call := a.made()
	if call == nil || call != result.call {
		return nil
	}
	c := result.change
	if call.returning.asking != nil {
		return nil
	}
	decided := call.returning.passed == len(a.returns)
	if c != nil && c.prepared && !c.settled && decided {
		return a.startCapturedChange(result, a.Config.Execution.FileHistoryBytes, a.Config.Execution.FileHistoryRecords)
	}
	if a.historyWork != nil || !a.canContinue() {
		call.result = &result
		return nil
	}
	if !decided {
		return a.passReply(call, result)
	}
	if c != nil && !c.prepared {
		if err := a.prepareChange(c); err != nil {
			result = refused(result, err.Error())
		}
		return a.finishCall(result)
	}
	e := *result.evidence
	e.Output, e.Title, e.Error = a.Variables.Redact(e.Output), a.Variables.Redact(e.Title), a.Variables.Redact(e.Error)
	e.Diff, e.Command = a.Variables.Redact(e.Diff), a.Variables.Redact(e.Command)
	a.hideRow(&e)
	if title := []rune(e.Title); len(title) > maxHeadline {
		e.Title = string(title[:maxHeadline-1]) + "…"
	}
	if failure := []rune(e.Error); len(failure) > 1024 {
		e.Error = string(failure[:1023]) + "…"
	}
	e.Output = cutReply(e.Output, call.budget)
	a.drainJobs()
	if !a.storeDeliveries() {
		a.passCall()
		a.agentStopped = true
		a.unrecorded(result)
		return nil
	}
	run, settles := a.settledBy(result)
	if settles {
		e.ID, e.Directory = run.ID, a.Variables.Redact(run.Directory)
	} else if len(call.jobs) == 1 {
		e.ID = call.jobs[0]
	}
	reply := func() session.Message {
		m := e.Message()
		m.Call = &session.Call{ID: call.request.ID, Name: call.request.Name}
		return m
	}
	candidate := a.Session.Clone()
	candidate.Add(reply())
	_, err := a.chatBudget(candidate)
	var overflow *provider.ContextError
	if errors.As(err, &overflow) && !call.compacted {
		call.compacted, call.result = true, &result
		return a.deferCall()
	}
	for errors.As(err, &overflow) && len(e.Output) > 256 {
		whole := strings.TrimSuffix(e.Output, replyCut)
		e.Output = cutReply(whole, len(whole)/2)
		candidate.Messages = candidate.Messages[:len(candidate.Messages)-1]
		candidate.Add(reply())
		_, err = a.chatBudget(candidate)
	}
	if settles {
		candidate.DeliveredRuns = append(candidate.DeliveredRuns, result.job)
		for _, row := range a.writeRows(result.job) {
			candidate.Share(row)
		}
	}
	a.cancelCall()
	if err != nil {
		a.notice = err.Error()
		a.passCall()
		a.agentStopped = true
		a.unrecorded(result)
		return nil
	}

	if err := a.Store.Save(candidate); err != nil {
		a.notice = "tool reply not saved: " + err.Error()
		a.passCall()
		a.agentStopped = true
		a.unrecorded(result)
		return nil
	}
	a.passCall()
	a.progressed()
	if !call.returning.asked {
		a.toolCalls++
	}
	if a.Session = candidate; settles {
		a.settledRuns[result.job] = true
	}
	a.unread = a.unread || e.Error != "" || !result.rest && !call.rest
	if a.unread || len(a.waitingCalls()) > 0 {
		return a.continueEvidence()
	}
	return nil
}

// deferCall requests compaction while keeping the pending call, or pauses the turn if compaction cannot start. the
// room is for the call, whatever prompt an earlier compaction was to make room for.
func (a *App) deferCall() tea.Cmd {
	a.pendingPrompt = ""
	a.notice = "tool call pending; compact context before adding its reply"
	decline := "pause without making the call"
	if a.made() != nil {
		decline = "pause; the call was made and its reply is not kept"
	}

	if a.compactsUnasked() {
		cmd := a.startCompact()
		if !a.busy {
			a.abandonCall()
		}
		return cmd
	}

	return a.raise(a.roomQuestion("compact before the tool's reply?", item{"yes", "yes", "archive and compact"}, item{"no", "no", decline}))
}

// reconcileCall cancels a call whose privacy snapshot or conversation changed under it. a reply that waited for
// the user's answer goes with it, question and row: a call that is still wanted is made again and asks again,
// and one that is not is told to the model. a change of mode leaves a call and its question as they are, and a
// reply that was kept back holds nothing a change could concern: its call is not made again. neither is one that
// started a job, or the job would run twice; when its tools are loaded again, the turn goes on without the answer.
func (a *App) reconcileCall() {
	call := a.made()
	if call == nil {
		return
	}
	moved := call.session != a.Session.ID || call.generation != a.generation
	ownerChanged := moved || call.runtime != a.plugins
	if call.returning.kept && !moved && !a.agentStopped {
		return
	}
	if !moved && !a.agentStopped && (call.early || ownerChanged && a.goOn(call)) {
		return
	}
	if !ownerChanged && !a.agentStopped && (len(call.jobs) > 0 || call.variables.Equal(a.Variables)) {
		return
	}

	waited := call.returning.asking != nil || call.result != nil && (call.result.read != nil || call.result.change != nil)
	authorized := a.changeAuthorized()
	changed := call.result != nil && call.result.change != nil && call.result.change.settled
	a.cancelCall()
	again := !ownerChanged && !changed && !authorized
	if !again {
		a.passCall()
	}

	if waited {
		a.dropHeld()
	}
	end := func(text, shown, status string) {
		a.agentStopped = true
		a.unanswered(text, shown, status)
		a.dropWaiting("the turn was stopped")
	}

	if authorized {
		if !moved {
			end("the tool context changed after authorizing the file change; its outcome is still being saved. inspect the file before changing it again.", "tool reply dropped · file change outcome is being saved", "tool context changed · inspect the file")
		}
		return
	}
	if changed {
		if !moved {
			text := "the file change was applied, but its tool reply was dropped when the tool context changed. read the file before changing it again."
			if call.result.change.uncertain {
				text = "the file was replaced, but its final state or durability could not be verified. its tool reply was dropped when the tool context changed; inspect the file before retrying."
			}
			end(text, "the file was replaced · its tool reply was dropped", "tool context changed · inspect the changed file before retrying")
		}
		return
	}
	if !moved && !again && !a.agentStopped {
		outcome := "it was not finished; look at what it was to do before you repeat it."
		if waited {
			outcome = "nothing was shared or changed."
		} else if call.result != nil {
			outcome = "it was made, but its answer was not kept."
		}
		end("the call to "+call.request.Name+" was dropped when the tools were loaded again. "+outcome, "the call to "+call.request.Name+" was dropped: the tools were loaded again", "the tools were loaded again · the request was dropped")
	}
}

// cancelCall drops an outstanding call without consuming the request that asked for it.
func (a *App) cancelCall() {
	if call := a.made(); call != nil {
		a.revokeCapturedChange(call)
		call.returning.close()
		call.cancel()
		a.taken().made = nil
	}
}
