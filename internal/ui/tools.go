package ui

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/variables"
)

// inlineTimeout is the longest a tool answered in place may take to reply.
const inlineTimeout = 30 * time.Second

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
}

// toolResult is what a tool answers a call with: the text for the assistant and the line that names it on its row,
// or why it failed. a file it would change or has read is the workspace's to decide on first.
type toolResult struct {
	text, summary, failure string
	change                 *fileChange
	read                   *fileRead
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
		session: a.Session.ID, generation: a.generation, directory: a.runDirectory(),
		variables: pending.prepared.variables, cancel: cancel, budget: budget,
	}
	pending.made = call
	evidence := a.replyOf(pending.Call, "")
	reply := func(r toolResult) toolReplyMsg {
		answer := evidence
		answer.Output, answer.Title, answer.Error = r.text, r.summary, r.failure
		return toolReplyMsg{call: call, evidence: &answer, change: r.change, read: r.read}
	}

	err := pending.prepared.err
	if err == nil {
		err = run(ctx, call, func(r toolResult) {
			defer cancel()
			a.post(reply(r))
		})
	}
	if err != nil {
		return a.finishCall(reply(toolResult{failure: "the call was not made: " + err.Error()}))
	}
	return a.next()
}

// runInPlace calls a tool of a package whose reply is what the assistant reads next.
func (a *App) runInPlace(ctx context.Context, call *toolCall, answer func(toolResult)) error {
	data, err := json.Marshal(map[string]any{"arguments": call.prepared.arguments, "session": call.session, "directory": call.directory, "budget": call.budget})
	if err != nil {
		return err
	}
	definition := call.prepared.definition
	binding := plugin.InvocationBinding{Kind: "tool", Name: definition.Name, Method: "run", Owner: definition.Owner, Lease: definition.Lease, Callback: definition.Callback, Revision: definition.Revision}
	ctx, cancel := context.WithTimeout(ctx, inlineTimeout)
	invocation, err := call.runtime.BeginInvocation(ctx, plugin.InvocationRequest{Binding: binding, Data: data, Timeout: inlineTimeout})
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

// inlineReply reads what a tool answered in place: text, or text with the one line that names it on its row.
// a tool that changes a file leaves the change to the workspace, and one whose reply holds a file of the
// user's names the file, so the workspace can ask before the assistant is given it.
func inlineReply(data json.RawMessage) toolResult {
	var text string
	var shaped struct {
		Text    *string     `json:"text"`
		Summary string      `json:"summary"`
		Change  *fileChange `json:"change"`
		Read    *fileRead   `json:"read"`
	}
	r := toolResult{text: string(data)}
	switch {
	case json.Unmarshal(data, &text) == nil:
		r.text = text
	case json.Unmarshal(data, &shaped) == nil && shaped.Text != nil:
		r = toolResult{text: *shaped.Text, summary: strings.Join(strings.Fields(shaped.Summary), " "), change: shaped.Change, read: shaped.Read}
	}
	if r.read != nil && strings.TrimSpace(r.read.Path) == "" {
		r.read = nil
	}
	r.text, r.summary = strings.ToValidUTF8(r.text, "\uFFFD"), strings.ToValidUTF8(r.summary, "\uFFFD")
	return r
}
