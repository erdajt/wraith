package ui

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/contextual"
	"github.com/erdajt/wraith/internal/judge"
	"github.com/erdajt/wraith/internal/provider"
	"github.com/erdajt/wraith/internal/runner"
	"github.com/erdajt/wraith/internal/session"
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

// runPendingTool checks output access and budgets, persists bounded tool evidence and resumes the agent when ready.
func (a *App) runPendingTool() tea.Cmd {
	if a.agentStopped {
		a.pendingTool = nil
		a.cancelOutputRead()
		return nil
	}
	if a.pendingTool != nil && a.pendingTool.Tool == "task_stop" {
		return a.replyStop()
	}
	a.reconcileOutputRead()
	if a.pendingTool == nil || !a.canContinue() {
		return nil
	}
	if a.outputRead != nil {
		if a.outputRead.result != nil {
			return a.finishOutputRead(*a.outputRead.result)
		}
		return nil
	}
	if _, inline := a.inline(a.pendingTool.Name); a.pendingTool.Tool == "extension" && !inline {
		request := *a.pendingTool
		a.pendingTool = nil
		if a.unasked(request.Name) || a.dangerous {
			return a.proposeExtension(request.Name, request.Arguments)
		}
		if a.mode() == "auto" {
			// the check reads the arguments as the model wrote them, with private values still as references.
			return a.startJudge(judge.Action{Tool: request.Name, Arguments: a.Variables.Redact(string(request.Arguments))}, nil, &request)
		}
		return a.raise("tool approval", func() tea.Cmd { return a.proposeExtension(request.Name, request.Arguments) })
	}
	if a.agentReads >= a.Config.Execution.MaxReads {
		// the turn ends here, but it is not stopped: a later completion still calls the model with a fresh budget.
		a.pendingTool = nil
		a.toolNotice("tool call limit reached for this turn; the call was not made and the turn ends here. a command that is still running notifies you when it finishes")
		a.notice = "tool call limit reached · the assistant continues when a job finishes or you send a prompt"
		return nil
	}

	request := *a.pendingTool
	var record runner.Record
	for _, job := range a.jobs.Snapshot() {
		if job.Record.ID == request.ID {
			record = job.Record
		}
		if job.Record.ID == request.ID && job.Err != nil {
			a.pendingTool, a.agentStopped = nil, true
			a.notice = "output result is not saved; inspect /jobs before continuing"
			return nil
		}
	}

	used, budgetErr := a.chatBudget(a.Session)
	var overflow *provider.ContextError
	if budgetErr != nil && !errors.As(budgetErr, &overflow) {
		a.notice = budgetErr.Error()
		return nil
	}
	remaining := a.contextLimit() - a.Config.Predict - 128 - used
	available := min(a.Config.Execution.OutputContext, max(0, remaining-256))
	budget := min(a.Config.Execution.OutputContext, available*3)
	if budget < 256 {
		return a.deferOutputRead()
	}

	if request.Tool == "extension" {
		return a.callInline(request, budget)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	state := &outputReadState{
		owner: a.conversation, pending: a.pendingTool, request: request, runtime: a.plugins,
		session: a.Session.ID, generation: a.generation, mode: a.protocol(),
		variables: a.Variables, cancel: cancel,
	}
	a.outputRead = state
	if a.workspaceScans == nil {
		a.workspaceScans = &workspaceScanStore{}
	}
	scans, history := a.workspaceScans, a.history()
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		defer cancel()
		a.post(readToolOutput(ctx, state, scans, history, record, budget))
	}()
	return a.next()
}

// finishOutputRead saves a current read before advancing its cursor or starting a response.
func (a *App) finishOutputRead(result outputReadMsg) tea.Cmd {
	a.reconcileOutputRead()
	if a.outputRead != result.state {
		return nil
	}
	if !a.canContinue() {
		a.outputRead.result = &result
		return nil
	}
	request := result.state.request
	for _, job := range a.jobs.Snapshot() {
		if job.Record.ID != request.ID {
			continue
		}
		if job.Err != nil {
			a.cancelOutputRead()
			a.pendingTool, a.agentStopped = nil, true
			a.notice = "output result is not saved; inspect /jobs before continuing"
			return nil
		}
		if !job.Record.ShareOutput || job.Record.OutputHidden {
			result.text, result.evidence = "task tool denied: output withheld by user", nil
		}
	}
	if record, ok := a.pendingRuns[request.ID]; ok && (!record.ShareOutput || record.OutputHidden) {
		result.text, result.evidence = "task tool denied: output withheld by user", nil
	}
	a.cancelOutputRead()
	if e := result.evidence; e != nil && e.Kind == "reply" {
		// whatever an extension answers reaches the model with private values as references.
		e.Output, e.Title, e.Error = a.Variables.Redact(e.Output), a.Variables.Redact(e.Title), a.Variables.Redact(e.Error)
		// a job the call ended has a notice of its own, which belongs above the reply that speaks of it.
		a.drainJobs()
		if !a.storeRuns() {
			a.pendingTool, a.agentStopped = nil, true
			return nil
		}
	}
	candidate := a.Session.Clone()
	message := session.Message{Role: "notice", Content: a.Variables.Redact(result.text)}
	if result.evidence != nil {
		message = result.evidence.Message()
	}
	candidate.Messages = append(candidate.Messages, message)
	if _, err := a.chatBudget(candidate); err != nil {
		var overflow *provider.ContextError
		if errors.As(err, &overflow) {
			return a.deferOutputRead()
		}
		a.notice = err.Error()
		return nil
	}

	if err := a.Store.Save(candidate); err != nil {
		a.notice = "output tool result not saved: " + err.Error()
		a.pendingTool, a.agentStopped = nil, true
		return nil
	}
	a.pendingTool = nil
	a.agentReads++
	a.Session = candidate
	return a.continueEvidence()
}

// toolNotice stores a reply the workspace wrote for a tool request and reports whether it was saved.
func (a *App) toolNotice(text string) bool {
	candidate := a.Session.Clone()
	candidate.Messages = append(candidate.Messages, session.Message{Role: "notice", Content: text})
	if err := a.Store.Save(candidate); err != nil {
		a.notice = "tool reply not saved: " + err.Error()
		return false
	}
	a.Session = candidate
	return true
}

// requestStop performs a stop the model asked for as soon as its reply is accepted, once.
// the stop never waits for the workspace, a budget or compaction; only the reply does.
func (a *App) requestStop() {
	a.stopping, a.stopReply = "", ""
	if a.pendingTool == nil || a.pendingTool.Tool != "task_stop" {
		return
	}
	for _, job := range a.jobs.Snapshot() {
		// a command that ended a moment ago is still listed; the reply waits for its result like a stopped one's.
		if job.Record.ID == a.pendingTool.ID && job.Record.Session == a.Session.ID && (a.jobs.Stop(job.Record.ID, "model") || !job.Record.Finished.IsZero()) {
			a.stopping = job.Record.ID
			return
		}
	}
	if record, finished := a.pendingRuns[a.pendingTool.ID]; finished && record.Session == a.Session.ID {
		// the command ended before the stop arrived; its own completion notice is the whole reply.
		return
	}
	a.stopReply = "task_stop: no running command with this id in this conversation"
}

// replyStop answers a stop request when the stopped command has ended and the workspace is free.
// the command's own completion notice is the reply, so the model sees how it really ended.
func (a *App) replyStop() tea.Cmd {
	if a.stopping != "" {
		for _, job := range a.jobs.Snapshot() {
			if job.Record.ID != a.stopping {
				continue
			}
			if job.Err != nil {
				a.pendingTool, a.agentStopped = nil, true
				a.notice = "stopped command is not saved; inspect /jobs before continuing"
			}
			return nil
		}
	}
	if !a.canContinue() {
		return nil
	}

	// every reply counts, so a model repeating stops ends its turn; the stop itself already happened.
	within := a.agentReads < a.Config.Execution.MaxReads
	a.agentReads++
	a.pendingTool = nil
	if a.stopReply != "" && !a.toolNotice(a.stopReply) {
		return nil
	}
	a.stopping = ""
	if !within {
		a.storeRuns()
		return nil
	}
	return a.continueEvidence()
}

// deferOutputRead requests compaction while retaining a pending read or pauses it if compaction cannot start.
func (a *App) deferOutputRead() tea.Cmd {
	a.notice = "output read pending; compact context before adding evidence"

	if a.compactMode() == "auto" {
		cmd := a.startCompact()
		if !a.busy {
			a.pendingTool, a.agentStopped = nil, true
		}
		return cmd
	}

	return a.raise("compaction", func() tea.Cmd {
		a.popup = &menu{Kind: "overflow", Title: "compact before reading command output?", Items: []item{{"yes", "yes", "archive and compact"}, {"no", "no", "pause without consuming output"}}}
		return nil
	})
}

// reconcileOutputRead cancels work whose privacy snapshot or conversation owner changed.
func (a *App) reconcileOutputRead() {
	state := a.outputRead
	if state == nil {
		return
	}
	ownerChanged := state.session != a.Session.ID || state.generation != a.generation || state.runtime != a.plugins || state.mode != a.protocol()
	if ownerChanged && a.pendingTool == state.pending {
		a.pendingTool = nil
	}
	if ownerChanged || state.pending != a.pendingTool || a.pendingTool == nil || !reflect.DeepEqual(state.request, *a.pendingTool) || a.agentStopped || !state.variables.Equal(a.Variables) {
		a.cancelOutputRead()
	}
}

// cancelOutputRead releases an outstanding read without consuming its pending request.
func (a *App) cancelOutputRead() {
	if a.outputRead != nil {
		a.outputRead.cancel()
		a.outputRead = nil
	}
}

// adoptAgent lets a task tool name a conversation this one started: the request then means the job that conversation works for,
// so one id reads and stops an agent however often it was resumed.
func (a *App) adoptAgent() {
	if c := a.background[a.pendingTool.ID]; c != nil && c.job != "" && !c.ended && c.Session.Parent == a.Session.ID {
		a.pendingTool.ID = c.job
	}
}

// expandID completes a job id the model gave in part, when exactly one job of this conversation begins with it.
// it returns what to tell the model when none does, or several do.
func (a *App) expandID(request *contextual.ToolRequest) string {
	if request.Tool == "extension" || len(request.ID) == 24 {
		return ""
	}
	ids := a.Session.RunIDs()
	if a.jobs != nil {
		for _, job := range a.jobs.Snapshot() {
			if job.Record.Session == a.Session.ID {
				ids[job.Record.ID] = true
			}
		}
	}
	matches := []string{}
	for id := range ids {
		if strings.HasPrefix(id, request.ID) {
			matches = append(matches, id)
		}
	}
	switch len(matches) {
	case 1:
		request.ID = matches[0]
		return ""
	case 0:
		return "task tool rejected: no job of this conversation has an id starting with " + request.ID
	}
	return "task tool rejected: several jobs of this conversation have an id starting with " + request.ID + "; give more of the id"
}
