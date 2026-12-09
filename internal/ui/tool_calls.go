package ui

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/contextual"
	"github.com/erdajt/wraith/internal/judge"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/provider"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/variables"
)

// inlineTimeout is the longest a tool answered in place may take to reply.
const inlineTimeout = 30 * time.Second

// toolCall is a call to a tool that is answered in place, from the moment it is made until its reply is stored.
type toolCall struct {
	owner               *conversation
	pending             *contextual.ToolRequest
	request             contextual.ToolRequest
	runtime             *plugin.Runtime
	session, generation string
	mode                string
	variables           variables.Snapshot
	cancel              context.CancelFunc
	result              *toolReplyMsg
	// budget is the room, in bytes, the conversation had for the reply when the call was made.
	budget int
	// compacted records that the context was already compacted to make room for the reply.
	compacted bool
	// invocation is the extension's side of the call; queries made inside it act for this conversation.
	invocation string
}

type toolReplyMsg struct {
	call     *toolCall
	evidence *session.Evidence
}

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

// runPendingTool takes the tool call the assistant asked for one step further: a tool that runs as a job goes to
// its approval, and a tool answered in place is called once the turn has a call left and the context has room.
func (a *App) runPendingTool() tea.Cmd {
	if a.agentStopped {
		a.pendingTool = nil
		a.cancelCall()
		return nil
	}
	a.reconcileCall()
	if a.pendingTool == nil {
		return nil
	}
	if a.call != nil {
		if a.call.result != nil && a.canContinue() {
			return a.finishCall(*a.call.result)
		}
		return nil
	}
	request := *a.pendingTool
	if _, inline := a.inline(request.Name); !inline {
		if !a.canContinue() {
			return nil
		}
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
	// the call itself never waits for a selection or an open menu, so what it does is done at once; only what
	// is written into the conversation waits for the workspace to be free.
	if a.busy {
		return nil
	}
	if a.agentReads >= a.Config.Execution.MaxReads {
		if !a.canContinue() {
			return nil
		}
		// the turn ends here, but it is not stopped: a later completion still calls the model with a fresh budget.
		a.pendingTool = nil
		a.toolNotice("tool call limit reached for this turn; the call was not made and the turn ends here. a command that is still running notifies you when it finishes")
		a.notice = "tool call limit reached · the assistant continues when a job finishes or you send a prompt"
		return nil
	}

	used, budgetErr := a.chatBudget(a.Session)
	var overflow *provider.ContextError
	if budgetErr != nil && !errors.As(budgetErr, &overflow) {
		a.notice = budgetErr.Error()
		return nil
	}
	remaining := a.contextLimit() - a.Config.Predict - 128 - used
	available := min(a.Config.Execution.OutputContext, max(0, remaining-256))
	if usage := a.Session.Usage; usage.InputEstimate > 0 && usage.Prompt > usage.InputEstimate {
		// the provider counts more tokens than the estimate does, and will for the reply too.
		available = int(float64(available) * float64(usage.InputEstimate) / float64(usage.Prompt))
	}
	budget := min(a.Config.Execution.OutputContext, available*3)
	if budget < 256 {
		if !a.canContinue() {
			return nil
		}
		return a.deferCall()
	}
	return a.callInline(request, budget)
}

// callInline makes a call to a tool that is answered in place and leaves its reply to finishCall.
// budget is the room, in bytes, the conversation has for the reply.
func (a *App) callInline(request contextual.ToolRequest, budget int) tea.Cmd {
	ctx, cancel := context.WithTimeout(context.Background(), inlineTimeout)
	call := &toolCall{
		owner: a.conversation, pending: a.pendingTool, request: request, runtime: a.plugins,
		session: a.Session.ID, generation: a.generation, mode: a.protocol(),
		variables: a.Variables, cancel: cancel, budget: budget,
	}
	a.call = call
	command := request.Name + " " + a.Variables.Redact(string(request.Arguments))
	reply := func(text, summary, failure string) toolReplyMsg {
		return toolReplyMsg{call: call, evidence: &session.Evidence{Kind: "reply", Tool: request.Name, Command: command, Title: summary, Output: text, Error: failure}}
	}

	definition, _ := a.inline(request.Name)
	schema, err := a.plugins.Manifest().ToolCatalog.Schema(request.Name)
	if err == nil {
		err = a.refreshVariables()
	}
	var arguments json.RawMessage
	if err == nil {
		// the call follows the snapshot its arguments are resolved with.
		call.variables = a.Variables
		arguments, err = resolveToolArguments(request.Arguments, a.Variables, schema)
	}
	var data []byte
	if err == nil {
		data, err = json.Marshal(map[string]any{"arguments": arguments, "session": a.Session.ID, "directory": a.Directory, "budget": budget})
	}
	var invocation *plugin.Invocation
	if err == nil {
		binding := plugin.InvocationBinding{Kind: "tool", Name: definition.Name, Method: "run", Owner: definition.Owner, Lease: definition.Lease, Callback: definition.Callback, Revision: definition.Revision}
		invocation, err = a.plugins.BeginInvocation(ctx, plugin.InvocationRequest{Binding: binding, Data: data, Timeout: inlineTimeout})
	}
	if err != nil {
		return a.finishCall(reply("", "", "the call was not made: "+err.Error()))
	}
	call.invocation = invocation.ID

	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		defer cancel()
		defer invocation.Close()
		for {
			event, err := invocation.Next(ctx)
			if err == nil && event.Error != "" {
				err = errors.New(event.Error)
			}
			if err != nil {
				a.post(reply("", "", err.Error()))
				return
			}
			if event.Final {
				text, summary := inlineReply(event.Data)
				a.post(reply(text, summary, ""))
				return
			}
		}
	}()
	return a.next()
}

// inlineReply reads what a tool answered in place: text, or text with the one line that names it on its row.
func inlineReply(data json.RawMessage) (text, summary string) {
	var shaped struct {
		Text    *string `json:"text"`
		Summary string  `json:"summary"`
	}
	switch {
	case json.Unmarshal(data, &text) == nil:
	case json.Unmarshal(data, &shaped) == nil && shaped.Text != nil:
		text, summary = *shaped.Text, strings.Join(strings.Fields(shaped.Summary), " ")
	default:
		text = string(data)
	}
	return strings.ToValidUTF8(text, "�"), strings.ToValidUTF8(summary, "�")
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

// finishCall stores the reply of a call that is still the conversation's, then calls the model.
// the call was made once and is not made again: a reply the context has no room for waits for compaction,
// and is shortened if it still does not fit after it.
func (a *App) finishCall(result toolReplyMsg) tea.Cmd {
	a.reconcileCall()
	call := a.call
	if call == nil || call != result.call {
		return nil
	}
	if !a.canContinue() {
		call.result = &result
		return nil
	}
	// whatever an extension answers reaches the model with private values as references. it is redacted whole
	// before anything is cut, so no part of a value is left behind by a cut that splits it.
	e := *result.evidence
	e.Output, e.Title, e.Error = a.Variables.Redact(e.Output), a.Variables.Redact(e.Title), a.Variables.Redact(e.Error)
	if title := []rune(e.Title); len(title) > 96 {
		e.Title = string(title[:95]) + "…"
	}
	if failure := []rune(e.Error); len(failure) > 1024 {
		e.Error = string(failure[:1023]) + "…"
	}
	e.Output = cutReply(e.Output, call.budget)
	// a job the call ended has a notice of its own, which belongs above the reply that speaks of it.
	a.drainJobs()
	if !a.storeRuns() {
		a.cancelCall()
		a.pendingTool, a.agentStopped = nil, true
		return nil
	}
	candidate := a.Session.Clone()
	candidate.Messages = append(candidate.Messages, e.Message())
	_, err := a.chatBudget(candidate)
	var overflow *provider.ContextError
	if errors.As(err, &overflow) && !call.compacted {
		call.compacted, call.result = true, &result
		return a.deferCall()
	}
	for errors.As(err, &overflow) && len(e.Output) > 256 {
		whole := strings.TrimSuffix(e.Output, replyCut)
		e.Output = cutReply(whole, len(whole)/2)
		candidate.Messages[len(candidate.Messages)-1] = e.Message()
		_, err = a.chatBudget(candidate)
	}
	a.cancelCall()
	if err != nil {
		a.notice = err.Error()
		a.pendingTool, a.agentStopped = nil, true
		return nil
	}

	if err := a.Store.Save(candidate); err != nil {
		a.notice = "tool reply not saved: " + err.Error()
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

// deferCall requests compaction while keeping the pending call, or pauses the turn if compaction cannot start.
func (a *App) deferCall() tea.Cmd {
	a.notice = "tool call pending; compact context before adding its reply"
	decline := "pause without making the call"
	if a.call != nil {
		decline = "pause; the call was made and its reply is not kept"
	}

	if a.compactMode() == "auto" {
		cmd := a.startCompact()
		if !a.busy {
			a.pendingTool, a.agentStopped = nil, true
		}
		return cmd
	}

	return a.raise("compaction", func() tea.Cmd {
		a.popup = &menu{Kind: "overflow", Title: "compact before the tool's reply?", Items: []item{{"yes", "yes", "archive and compact"}, {"no", "no", decline}}}
		return nil
	})
}

// reconcileCall cancels a call whose privacy snapshot or conversation changed under it.
func (a *App) reconcileCall() {
	call := a.call
	if call == nil {
		return
	}
	ownerChanged := call.session != a.Session.ID || call.generation != a.generation || call.runtime != a.plugins || call.mode != a.protocol()
	if ownerChanged && a.pendingTool == call.pending {
		a.pendingTool = nil
	}
	if ownerChanged || call.pending != a.pendingTool || a.pendingTool == nil || !reflect.DeepEqual(call.request, *a.pendingTool) || a.agentStopped || !call.variables.Equal(a.Variables) {
		a.cancelCall()
	}
}

// cancelCall drops an outstanding call without consuming the request that asked for it.
func (a *App) cancelCall() {
	if a.call != nil {
		a.call.cancel()
		a.call = nil
	}
}
