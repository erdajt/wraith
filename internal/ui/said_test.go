package ui

import (
	"slices"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/contextual"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/session"
)

// said is the finished answer a provider makes of what a model without native calls wrote.
func said(content string) ollama.Response {
	answer := ollama.Response{Done: true, Message: session.Message{Role: "assistant", Content: content}}
	if text, call, err := contextual.Take(content); err == nil && call != nil {
		answer.Message.Content, answer.Calls = text, []session.Call{*call}
	}
	return answer
}

// saved is that answer as it is saved, with its call.
func saved(content string) session.Message {
	answer := said(content)
	if len(answer.Calls) > 0 {
		answer.Message.Call = &answer.Calls[0]
	}
	return answer.Message
}

// show puts on screen what a model without native calls has written so far, as a provider streams it.
func show(a *App, written string) {
	var writing contextual.Writing
	a.drafts.calls = [ollama.MaxCalls]draftCall{}
	text, calls := writing.Take(written, true)
	for _, delta := range calls {
		call := &a.drafts.calls[delta.Index]
		call.seen = true
		call.name.WriteString(delta.Name)
		call.arguments.WriteString(delta.Arguments)
	}
	a.partial.Content = text
	a.drafts.refresh(text)
}

// requestsTool takes up one tool call of a turn that is under way.
func requestsTool(a *App, name, arguments string) tea.Cmd {
	a.agentStopped = false
	a.queueCalls([]session.Call{{ID: "call_" + session.ID(), Name: name, Arguments: []byte(arguments)}})
	return a.runCall()
}

// unasked reports whether a tool is registered to run without an approval.
func unasked(a *App, name string) bool {
	return slices.ContainsFunc(a.plugins.Manifest().Tools, func(d plugin.ToolDefinition) bool { return d.Name == name && d.Approval == "none" })
}
