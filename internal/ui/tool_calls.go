package ui

import (
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/contextual"
	"github.com/erdajt/wraith/internal/modeltool"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/provider"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/variables"
)

// inline finds the definition of a tool that is answered in place: no approval, no job, and its reply is
// what the assistant reads next.
func (a *App) inline(name string) (plugin.ToolDefinition, bool) {
	if a.plugins == nil || name == "" {
		return plugin.ToolDefinition{}, false
	}
	definitions := a.plugins.Manifest().Tools
	index := slices.IndexFunc(definitions, func(d plugin.ToolDefinition) bool { return d.Name == name && d.Inline })
	if index < 0 {
		return plugin.ToolDefinition{}, false
	}
	return definitions[index], true
}

// runCall takes the call the assistant asked for one step further: to its gates, and once they allowed it to its
// start. a tool answered in place starts when the context has room. a command of the user's own that waits to be
// decided on goes first.
// the call never waits for a selection or a menu; the room shrinks when the provider counts more than the estimate.
func (a *App) runCall() tea.Cmd {
	if a.admission != nil {
		return nil
	}
	command := a.taken() != nil && a.taken().Name == contextual.CommandTool
	if a.agentStopped && !command {
		a.passCall()
		return nil
	}
	a.reconcileCall()
	call := a.taken()
	if call == nil || a.historyWork != nil && !command {
		return nil
	}
	if call.made != nil {
		if call.made.result != nil && a.canContinue() {
			return a.finishCall(*call.made.result)
		}
		return nil
	}
	if a.busy {
		return nil
	}

	request := call.Call
	if call.gating.asking == nil && call.gating.launch == nil && a.outOfCalls() {
		if !command && !a.canContinue() {
			return nil
		}
		a.passCall()
		if command {
			a.refuseCall("requested command")
		} else {
			a.refuseCall("call to " + request.Name)
		}
		return nil
	}
	if p := a.proposal; p != nil && p.call != call {
		return nil
	}
	if a.gated(call) {
		return a.askGates(call)
	}
	if _, inline := a.inline(request.Name); !inline {
		if a.historyWork != nil || call.gating.launch == nil && !a.canContinue() {
			return nil
		}
		return a.startCall(call)
	}

	used, budgetErr := a.chatBudget(a.Session)
	var overflow *provider.ContextError
	if budgetErr != nil && !errors.As(budgetErr, &overflow) {
		a.notice = budgetErr.Error()
		return nil
	}
	remaining := a.contextLimit() - a.reserve() - 128 - used
	available := min(a.Config.Execution.OutputContext, max(0, remaining-256))
	if usage := a.Session.Usage; usage.InputEstimate > 0 && usage.Prompt > usage.InputEstimate {
		available = int(float64(available) * float64(usage.InputEstimate) / float64(usage.Prompt))
	}
	budget := min(a.Config.Execution.OutputContext, available*3)
	if budget < 256 {
		if !a.canContinue() {
			return nil
		}
		return a.deferCall()
	}
	return a.makeCall(call, budget, a.runInPlace)
}

// preparedCall is what a call runs with: its tool and its arguments with the private values in them, taken once
// before the gates are asked, so what they allowed is what runs.
type preparedCall struct {
	runtime    *plugin.Runtime
	variables  variables.Snapshot
	definition plugin.ToolDefinition
	schema     *modeltool.Schema
	arguments  json.RawMessage
	err        error
}

// preparedNow reports whether a call is prepared with the tools and private values there are now.
func (a *App) preparedNow(call *pendingCall) bool {
	p := call.prepared
	if p == nil || p.runtime != a.plugins || !p.variables.Equal(a.Variables) {
		return false
	}
	return p.definition.Name == "" || slices.ContainsFunc(a.plugins.Manifest().Tools, func(d plugin.ToolDefinition) bool { return reflect.DeepEqual(d, p.definition) })
}

// prepareCall finds the tool of a call and fills in its private values. a command keeps its references: they are
// filled in where it is approved.
func (a *App) prepareCall(call *pendingCall) {
	err := a.refreshVariables()
	p := &preparedCall{runtime: a.plugins, variables: a.Variables, err: err}
	call.prepared = p
	if err != nil {
		return
	}
	if call.Name == contextual.CommandTool {
		_, p.err = contextual.Command(call.Call)
		return
	}
	if a.plugins == nil {
		p.err = errors.New("no tool named " + call.Name + " is available now")
		return
	}

	manifest := a.plugins.Manifest()
	index := slices.IndexFunc(manifest.Tools, func(d plugin.ToolDefinition) bool { return d.Name == call.Name })
	if index < 0 {
		p.err = errors.New("no tool named " + call.Name + " is available now")
		return
	}
	p.definition = manifest.Tools[index]
	if p.schema, p.err = manifest.ToolCatalog.Schema(call.Name); p.err == nil {
		p.arguments, p.err = resolveToolArguments(call.Arguments, a.Variables, p.schema, p.definition.FreeText)
	}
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
// file the call proposes is decided and made first, and only once. the reply is
// redacted whole before it is cut, so no cut leaves part of a value; a job the call ended gets its notice above it.
// a change the user was asked about does not count toward the calls a turn may make unasked. a file the call
// read is the user's to share first, where reads ask.
func (a *App) finishCall(result toolReplyMsg) tea.Cmd {
	a.reconcileCall()
	call := a.made()
	if call == nil || call != result.call {
		return nil
	}
	if result.change != nil && result.change.committing {
		return nil
	}
	if a.historyWork != nil || !a.canContinue() {
		call.result = &result
		return nil
	}
	if result.read != nil && !result.read.settled {
		return a.offerRead(result)
	}
	if result.change != nil && !result.change.settled {
		return a.offerChange(result)
	}
	e := *result.evidence
	e.Output, e.Title, e.Error = a.Variables.Redact(e.Output), a.Variables.Redact(e.Title), a.Variables.Redact(e.Error)
	e.Diff = a.Variables.Redact(e.Diff)
	if title := []rune(e.Title); len(title) > 96 {
		e.Title = string(title[:95]) + "…"
	}
	if failure := []rune(e.Error); len(failure) > 1024 {
		e.Error = string(failure[:1023]) + "…"
	}
	e.Output = cutReply(e.Output, call.budget)
	a.drainJobs()
	if !a.storeRuns() {
		a.passCall()
		a.agentStopped = true
		a.unrecorded(result)
		return nil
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
	if (result.change == nil || !result.change.asks) && (result.read == nil || !result.read.asks) {
		a.toolCalls++
	}
	a.Session = candidate
	return a.continueEvidence()
}

// toolNotice stores a reply the workspace wrote for a tool request and reports whether it was saved.
// shown is what its row says to the user where the reply is worded for the model.
func (a *App) toolNotice(text, shown string) bool {
	candidate := a.Session.Clone()
	candidate.Add(session.Message{Role: "notice", Content: text, Shown: shown})
	if err := a.Store.Save(candidate); err != nil {
		a.notice = "tool reply not saved: " + err.Error()
		return false
	}
	a.Session = candidate
	return true
}

// deferCall requests compaction while keeping the pending call, or pauses the turn if compaction cannot start.
func (a *App) deferCall() tea.Cmd {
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

	return a.raise("compaction", func() tea.Cmd {
		a.popup = &menu{Kind: "overflow", Title: "compact before the tool's reply?", Items: compactChoices(item{"yes", "yes", "archive and compact"}, item{"no", "no", decline})}
		return nil
	})
}

// reconcileCall cancels a call whose privacy snapshot or conversation changed under it. a reply that waited for
// the user's answer goes with it, question and row: a call that is still wanted is made again and asks again,
// and one that is not is told to the model. a change of mode leaves a call and its question as they are.
func (a *App) reconcileCall() {
	call := a.made()
	if call == nil {
		return
	}
	moved := call.session != a.Session.ID || call.generation != a.generation
	ownerChanged := moved || call.runtime != a.plugins
	if !ownerChanged && !a.agentStopped && call.variables.Equal(a.Variables) {
		return
	}

	waited := call.result != nil && (call.result.read != nil || call.result.change != nil)
	authorized := a.changeAuthorized()
	changed := call.result != nil && call.result.change != nil && call.result.change.settled
	a.cancelCall()
	again := !ownerChanged && !changed && !authorized
	if !again {
		a.passCall()
	}
	if !waited {
		return
	}

	a.dropHeld()
	if a.popup != nil && slices.Contains([]string{"read", "read-preview", "change", "change-preview"}, a.popup.Kind) {
		a.popup = nil
	}

	if authorized {
		if !moved {
			a.agentStopped = true
			a.unanswered("the tool context changed after authorizing the file change; its outcome is still being saved. inspect the file before changing it again.", "tool reply dropped · file change outcome is being saved", "tool context changed · inspect the file")
		}
		return
	}
	if changed {
		if !moved {
			a.agentStopped = true
			text := "the file change was applied, but its tool reply was dropped when the tool context changed. read the file before changing it again."
			if call.result.change.uncertain {
				text = "the file was replaced, but its final state or durability could not be verified. its tool reply was dropped when the tool context changed; inspect the file before retrying."
			}
			a.unanswered(text, "the file was replaced · its tool reply was dropped", "tool context changed · inspect the changed file before retrying")
		}
		return
	}
	if !moved && !again && !a.agentStopped {
		a.agentStopped = true
		a.unanswered("the call to "+call.request.Name+" was dropped before the user decided on it: the tools were loaded again. nothing was shared or changed.", "the call to "+call.request.Name+" was dropped: the tools were loaded again", "the tools were loaded again · the request that waited was dropped")
	}
}

// cancelCall drops an outstanding call without consuming the request that asked for it.
func (a *App) cancelCall() {
	if call := a.made(); call != nil {
		a.revokeCapturedChange(call)
		call.cancel()
		a.taken().made = nil
	}
}
