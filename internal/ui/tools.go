package ui

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/variables"
)

// inlineTimeout is the longest a tool answered in place may take to reply, unless it is a long one.
const inlineTimeout = 30 * time.Second

// tool is how the loop makes a call. it tells the loop what it has to know of a command, a job or a tool answered in
// place, which it knows none of by name.
type tool struct {
	// offer is what the assistant is told of it.
	offer ollama.Offer
	// label is what a refusal calls it, where the tool has no row of its own to say so on.
	label string
	// free says that nobody is asked about it.
	free bool
	// prepare checks a call and fills in what it runs with.
	prepare func(*pendingCall, *preparedCall) error
	// propose is what a call would run, ask puts that to whoever decides, and start runs it. a tool answered in place
	// has run in place of the three.
	propose func(*pendingCall) (*proposal, error)
	ask     func() tea.Cmd
	start   func(p *proposal, asked bool) tea.Cmd
	run     toolRun
}

// toolOf returns the tool of the application's own with a name, or that of a package.
func (a *App) toolOf(name string) tool {
	if t, own := a.tools[name]; own {
		return t
	}
	t := tool{
		prepare: a.preparePackageCall, propose: a.proposeJob, ask: a.offer,
		start: func(p *proposal, _ bool) tea.Cmd { return a.runExtension(*p) },
	}
	definition, _ := a.packageTool(name)
	t.free = definition.Approval == "none"
	if definition.Inline {
		t.run = a.runInPlace
	}
	return t
}

// packageTool finds the definition of a tool that a package registered, where this conversation may use it.
func (a *App) packageTool(name string) (plugin.ToolDefinition, bool) {
	if a.plugins == nil {
		return plugin.ToolDefinition{}, false
	}
	definitions := a.plugins.Manifest().Tools
	index := slices.IndexFunc(definitions, func(d plugin.ToolDefinition) bool { return d.Name == name })
	if index < 0 || definitions[index].Own && a.Session.Parent != "" {
		return plugin.ToolDefinition{}, false
	}
	return definitions[index], true
}

// preparePackageCall checks a call against the schema of its tool and fills in its private values.
func (a *App) preparePackageCall(call *pendingCall, p *preparedCall) (err error) {
	definition, found := a.packageTool(call.Name)
	if !found {
		return errors.New("no tool named " + call.Name + " is available now")
	}
	p.definition = definition
	if p.schema, err = a.plugins.Manifest().ToolCatalog.Schema(call.Name); err != nil {
		return err
	}
	p.arguments, err = resolveToolArguments(call.Arguments, p.variables, p.schema, definition)
	return err
}

// toolCall is a call that is out to its tool, from the moment it is made until its reply is stored. budget is the
// room, in bytes, the conversation has for the reply; queries made inside invocation, the extension's side of the
// call, act for this conversation.
type toolCall struct {
	owner               *conversation
	request             session.Call
	prepared            *preparedCall
	runtime             *plugin.Runtime
	session, generation string
	directory           string
	variables           variables.Snapshot
	cancel              context.CancelFunc
	result              *toolReplyMsg
	budget              int
	compacted           bool
	invocation          string
	returning           returning
	jobs                []string
	meanwhile           plugin.Meanwhile
	since               time.Time
	early, hidden, rest bool
	changed             string
	reply               func(toolResult) toolReplyMsg
}

// toolResult is what a tool answers a call with: the text for the assistant and the line that names it on its row,
// or why it failed. a file it would change or has read is the workspace's to decide on first.
type toolResult struct {
	text, summary, failure string
	change                 *fileChange
	read                   *fileRead
	job                    string
	rest                   bool
	row                    plugin.Row
}

// toolRun makes a call. it returns at once and answers once, from any goroutine but the one it was called on; an
// error means that the call was not made and has no other answer. ctx ends with the call.
type toolRun func(ctx context.Context, call *toolCall, answer func(toolResult)) error

// toolReplyMsg is the answer of a tool as the loop stores it. it is dropped when its call is not out any more.
type toolReplyMsg struct {
	call     *toolCall
	evidence *session.Evidence
	change   *fileChange
	read     *fileRead
	job      string
	rest     bool
}

// makeCall hands a call that may run to its tool and leaves the answer to finishCall. the call keeps the private
// values its arguments were filled in with.
func (a *App) makeCall(pending *pendingCall, budget int, run toolRun) tea.Cmd {
	if !a.preparedNow(pending) {
		a.prepareCall(pending)
	}
	ctx, cancel := context.WithCancel(context.Background())
	call := &toolCall{
		owner: a.conversation, request: pending.Call, prepared: pending.prepared, runtime: a.plugins,
		session: a.Session.ID, generation: a.generation, directory: pending.prepared.directory,
		variables: pending.prepared.variables, cancel: cancel, budget: budget, hidden: pending.gating.hidden, rest: pending.gating.rest, changed: a.Variables.Redact(pending.changed()),
	}
	call.returning.asked = pending.gating.asked
	pending.made = call
	evidence := a.replyOf(pending.Call, "")
	evidence.Changed = pending.changed()
	call.reply = func(r toolResult) toolReplyMsg {
		answer := evidence
		answer.Output, answer.Title, answer.Error = r.text, r.summary, r.failure
		answer.Detail, answer.Facts = r.row.Detail, r.row.Facts
		if prepared := pending.prepared.change; prepared != nil && r.failure == "" {
			change := *prepared
			r.change = &change
		}
		return toolReplyMsg{call: call, evidence: &answer, change: r.change, read: r.read, job: r.job, rest: r.rest}
	}

	err := pending.prepared.err
	if err == nil {
		err = run(ctx, call, func(r toolResult) {
			defer cancel()
			a.post(call.reply(r))
		})
	}
	if err != nil {
		return a.finishCall(call.reply(toolResult{failure: "the call was not made: " + err.Error()}))
	}
	return a.next()
}

// runInPlace calls a tool of a package whose reply is what the assistant reads next.
func (a *App) runInPlace(ctx context.Context, call *toolCall, answer func(toolResult)) error {
	data, err := toolInput(map[string]any{"arguments": call.prepared.arguments, "session": call.session, "directory": call.directory, "budget": call.budget, "hidden": call.hidden, "rest": call.rest, "changed": call.changed}, call.prepared.state)
	if err != nil {
		return err
	}
	timeout := inlineTimeout
	if call.prepared.definition.Long {
		timeout = delegatedTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	invocation, err := call.runtime.BeginInvocation(ctx, plugin.InvocationRequest{Binding: call.prepared.definition.Binding("run"), Data: data, Timeout: timeout})
	if err != nil {
		cancel()
		return err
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
				answer(toolResult{failure: err.Error()})
				return
			}
			if event.Final {
				answer(inlineReply(event.Data))
				return
			}
		}
	}()
	return nil
}

// toolInput is what the handler of a tool is given, with the state it left when it prepared the call.
func toolInput(input map[string]any, state json.RawMessage) ([]byte, error) {
	if len(state) != 0 {
		input["state"] = state
	}
	return json.Marshal(input)
}

// inlineReply reads what a tool answered in place: text, or text with the one line that names it on its row.
// a tool names the file it changes or reads before anybody is asked about the call, so a reply that names one tells
// what nobody decided on and is kept back. a reply that tells how a job ended names the job.
func inlineReply(data json.RawMessage) toolResult {
	var text string
	var shaped struct {
		Text    *string         `json:"text"`
		Summary string          `json:"summary"`
		Change  json.RawMessage `json:"change"`
		Read    json.RawMessage `json:"read"`
		Job     string          `json:"job"`
		Rest    bool            `json:"rest"`
		plugin.Row
	}
	r := toolResult{text: string(data)}
	switch {
	case json.Unmarshal(data, &text) == nil:
		r.text = text
	case plugin.ReadAnswer(data, &shaped) == nil && shaped.Text != nil:
		r = toolResult{text: *shaped.Text, summary: strings.Join(strings.Fields(shaped.Summary), " "), job: shaped.Job, rest: shaped.Rest, row: shaped.Row}
	}
	if shaped.Change != nil || shaped.Read != nil {
		return toolResult{failure: "the tool names a file in its reply; it has to do that in prepare. nothing was changed or shared"}
	}
	r.text, r.summary = strings.ToValidUTF8(r.text, "\uFFFD"), strings.ToValidUTF8(r.summary, "\uFFFD")
	return r
}
