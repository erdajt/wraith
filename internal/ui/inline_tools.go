package ui

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/contextual"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/session"
)

// inlineTimeout is the longest a tool answered in place may take to reply.
const inlineTimeout = 30 * time.Second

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

// callInline makes a call to a tool that is answered in place and leaves its reply to finishOutputRead.
// budget is the room, in bytes, the conversation has for the reply.
func (a *App) callInline(request contextual.ToolRequest, budget int) tea.Cmd {
	ctx, cancel := context.WithTimeout(context.Background(), inlineTimeout)
	state := &outputReadState{
		owner: a.conversation, pending: a.pendingTool, request: request, runtime: a.plugins,
		session: a.Session.ID, generation: a.generation, mode: a.protocol(),
		variables: a.Variables, cancel: cancel,
	}
	a.outputRead = state
	command := request.Name + " " + a.Variables.Redact(string(request.Arguments))
	reply := func(text, summary, failure string) outputReadMsg {
		return outputReadMsg{state: state, evidence: &session.Evidence{Kind: "reply", Tool: request.Name, Command: command, Title: summary, Output: text, Error: failure}}
	}

	definition, _ := a.inline(request.Name)
	schema, err := a.plugins.Manifest().ToolCatalog.Schema(request.Name)
	if err == nil {
		err = a.refreshVariables()
	}
	var arguments json.RawMessage
	if err == nil {
		// a private value changed under the call: the state follows the snapshot the arguments are resolved with.
		state.variables = a.Variables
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
		return a.finishOutputRead(reply("", "", "the call was not made: "+err.Error()))
	}
	state.invocation = invocation.ID

	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		defer cancel()
		defer invocation.Close()
		for {
			event, err := invocation.Next(ctx)
			if err == nil && event.Error != "" {
				a.post(reply("", "", event.Error))
				return
			}
			if err != nil {
				a.post(reply("", "", err.Error()))
				return
			}
			if event.Final {
				text, summary := inlineReply(event.Data, budget)
				a.post(reply(text, summary, ""))
				return
			}
		}
	}()
	return a.next()
}

// inlineReply reads what a tool answered in place: text, or text with the one line that names it on its row.
// the text is cut to the room the conversation has for it.
func inlineReply(data json.RawMessage, budget int) (text, summary string) {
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
	if cut := []rune(summary); len(cut) > 96 {
		summary = string(cut[:95]) + "…"
	}
	text = strings.ToValidUTF8(text, "�")
	if len(text) > budget {
		end := budget
		for end > 0 && !utf8.RuneStart(text[end]) {
			end--
		}
		text = text[:end] + "\n[reply cut: the conversation has no room for the rest]"
	}
	return text, summary
}
