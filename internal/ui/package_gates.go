package ui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/contextual"
	"github.com/erdajt/wraith/internal/plugin"
)

// packageReplyMsg is what a package answered to a question of the workspace, or why it did not.
type packageReplyMsg struct {
	answered func(json.RawMessage, error) tea.Cmd
	data     json.RawMessage
	err      error
}

// callDetails is what a call would do, as its gates are shown it: what a command would run with, or what the tool
// itself found out before.
type callDetails struct {
	Kind       string `json:"kind"`
	Text       string `json:"text"`
	Path       string `json:"path,omitempty"`
	Directory  string `json:"directory,omitempty"`
	Shell      string `json:"shell,omitempty"`
	Timeout    string `json:"timeout,omitempty"`
	Background bool   `json:"background,omitempty"`
	Added      int    `json:"added,omitempty"`
	Removed    int    `json:"removed,omitempty"`
	Cut        bool   `json:"cut,omitempty"`
}

// gateData is a call as a gate of a package sees it. private values are references: what a gate is told may leave the
// program, and what it answers goes to the assistant.
type gateData struct {
	ID          string          `json:"id"`
	Tool        string          `json:"tool"`
	Package     string          `json:"package,omitempty"`
	Description string          `json:"description,omitempty"`
	Arguments   json.RawMessage `json:"arguments"`
	Approval    string          `json:"approval"`
	Hides       bool            `json:"hides"`
	Session     string          `json:"session"`
	Turn        string          `json:"turn"`
	Directory   string          `json:"directory"`
	Details     *callDetails    `json:"details,omitempty"`
	Changed     string          `json:"changed,omitempty"`
	Edited      bool            `json:"edited,omitempty"`
	Unfit       *unfitEdit      `json:"unfit,omitempty"`
}

// decides lists the gates a call has to pass: its own tool, when that prepares it, those of packages, then those of
// the workspace.
func (a *App) decides(call *pendingCall) []gate {
	var all []gate
	if a.plugins != nil {
		if definition, _ := a.packageTool(call.Name); definition.Prepare != "" {
			all = append(all, a.preparation(a.plugins, definition))
		}
		for _, definition := range a.plugins.Gates() {
			all = append(all, a.packageGate(a.plugins, definition))
		}
	}
	return append(all, a.gates...)
}

// packageGate asks a package. one that was loaded again is another gate, also when nothing in it changed.
func (a *App) packageGate(runtime *plugin.Runtime, definition plugin.AskedDefinition) gate {
	return gate{
		name: definition.Name, revision: fmt.Sprintf("%p %s %d", runtime, definition.Lease, definition.Revision),
		decide: func(ctx context.Context, call *pendingCall, settle func(decision, error) tea.Cmd) tea.Cmd {
			data, err := a.gateData(call)
			if err != nil {
				return settle(decision{}, err)
			}
			return a.askPackage(ctx, runtime, call, plugin.InvocationRequest{Binding: definition.Binding(), Data: data}, func(data json.RawMessage, err error) tea.Cmd {
				return settle(readDecision(data, a.Variables.Redact), err)
			})
		},
	}
}

// preparation lets a tool look at what a call would do before anybody decides on it. what it finds is shown to the
// gates, and its state is given back to it when the call runs. its name has a space, so that no gate can take its place.
func (a *App) preparation(runtime *plugin.Runtime, definition plugin.ToolDefinition) gate {
	return gate{
		name: definition.Name + " tool", revision: fmt.Sprintf("%p %s %d", runtime, definition.Lease, definition.Revision),
		decide: func(ctx context.Context, call *pendingCall, settle func(decision, error) tea.Cmd) tea.Cmd {
			prepared := call.prepared
			input := map[string]any{"id": call.ID, "arguments": prepared.arguments, "session": a.Session.ID, "directory": prepared.directory, "changed": a.Variables.Redact(call.changed())}
			if definition.Inline {
				input["budget"] = call.room
			}
			data, err := json.Marshal(input)
			if err != nil {
				return settle(decision{}, err)
			}
			request := plugin.InvocationRequest{Binding: definition.Binding("prepare"), Data: data, Timeout: inlineTimeout}
			return a.askPackage(ctx, runtime, call, request, func(data json.RawMessage, err error) tea.Cmd {
				if err == nil {
					err = prepared.find(data)
				}
				failed := a.prepareCallChange(call)
				if err == nil && failed != nil {
					return settle(decision{Verdict: "deny", failed: failed}, nil)
				}
				if c := prepared.change; err == nil && c != nil {
					prepared.details = &callDetails{Kind: "diff", Text: c.unified, Path: c.target, Added: c.added, Removed: c.removed}
				}
				return settle(decision{Verdict: "allow"}, err)
			})
		},
	}
}

// prepareCallChange works out the change of a call, with the text the user saved for it when there is one.
func (a *App) prepareCallChange(call *pendingCall) error {
	c := call.prepared.change
	var failed error
	if c != nil {
		failed = a.prepareChange(c)
	}
	if err := a.layText(call); err != nil {
		return err
	}
	if failed == nil && c != nil && c.edited {
		failed = a.prepareChange(c)
	}
	return failed
}

// find takes what a tool found out about its call. a command is shown with everything it would run with, and a change
// to a file by what the workspace makes of it.
func (p *preparedCall) find(data json.RawMessage) error {
	var found struct {
		Details *struct {
			Kind       string `json:"kind"`
			Text       string `json:"text"`
			Path       string `json:"path"`
			TimeoutMS  int64  `json:"timeout_ms"`
			Background bool   `json:"background"`
		} `json:"details"`
		Change *fileChange     `json:"change"`
		State  json.RawMessage `json:"state"`
	}
	err := json.Unmarshal(data, &found)
	d := found.Details
	if err != nil || d != nil && (!slices.Contains([]string{"command", "text", "diff", "read"}, d.Kind) || d.TimeoutMS < 0 || d.TimeoutMS > delegatedTimeout.Milliseconds()) || found.Change != nil && (d != nil || !p.definition.Inline) {
		return errors.New("it gave no valid answer")
	}

	p.details, p.change, p.state = nil, found.Change, found.State
	if d == nil {
		return nil
	}
	p.details = &callDetails{Kind: d.Kind, Text: d.Text, Path: d.Path}
	if d.Kind == "command" {
		timeout := p.timeout
		if d.TimeoutMS > 0 {
			timeout = time.Duration(d.TimeoutMS) * time.Millisecond
		}
		p.details = p.command(d.Text, timeout, d.Background)
	}
	return nil
}

// command is a shell command as the gates see it.
func (p *preparedCall) command(text string, timeout time.Duration, background bool) *callDetails {
	return &callDetails{Kind: "command", Text: text, Directory: p.directory, Shell: p.shell, Timeout: timeout.String(), Background: background}
}

// askPackage puts a question about a call to a package.
func (a *App) askPackage(ctx context.Context, runtime *plugin.Runtime, call *pendingCall, request plugin.InvocationRequest, answered func(json.RawMessage, error) tea.Cmd) tea.Cmd {
	invocation, err := runtime.BeginInvocation(ctx, request)
	if err != nil {
		return answered(nil, err)
	}
	call.gating.invocation = invocation.ID
	return a.awaitPackage(ctx, invocation, answered)
}

// awaitPackage hands the one answer of a package back on the event loop, unless the question is over by then.
func (a *App) awaitPackage(ctx context.Context, invocation *plugin.Invocation, answered func(json.RawMessage, error) tea.Cmd) tea.Cmd {
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		defer invocation.Close()
		data, err := finalReply(ctx, invocation)
		a.post(packageReplyMsg{func(data json.RawMessage, err error) tea.Cmd {
			if ctx.Err() != nil {
				return nil
			}
			return answered(data, err)
		}, data, err})
	}()
	return a.next()
}

// gateData shows a call to a package.
func (a *App) gateData(call *pendingCall) ([]byte, error) {
	hidden, err := contextual.RedactCall(call.Call, a.Variables.Redact, a.Session.RunIDs())
	if err != nil {
		return nil, errors.New("its private values could not be hidden")
	}
	data := gateData{ID: call.ID, Tool: call.Name, Arguments: hidden.Arguments, Approval: "required", Hides: a.hides(call.Name), Session: a.Session.ID, Turn: a.turn(), Directory: a.Variables.Redact(call.prepared.directory), Changed: a.Variables.Redact(call.changed()), Edited: call.asSaved(), Unfit: call.gating.unfit}
	if definition, found := a.packageTool(call.Name); found {
		data.Approval, data.Package, data.Description = definition.Approval, plugin.PackageOf(definition.Owner), definition.Description
	}
	details := call.prepared.details
	if _, own := a.tools[call.Name]; own && call.Name == contextual.CommandTool {
		request, err := contextual.Command(hidden)
		if err != nil {
			return nil, err
		}
		details = call.prepared.command(request.Command, call.prepared.timeout, request.Background)
	}
	if details != nil {
		shown := *details
		for _, text := range []*string{&shown.Text, &shown.Path, &shown.Directory, &shown.Shell} {
			*text = a.Variables.Redact(*text)
		}
		if call.prepared.change != nil {
			shown.Text, shown.Cut = shortDiff(shown.Text)
		}
		data.Details = &shown
	}
	return json.Marshal(data)
}

// gateText bounds what a gate says to the assistant and on the row, in characters.
const gateText = 2000

// bounded hides the private values in a text a package wrote, and only then cuts it, so that no part of one stays.
func bounded(text string, redact func(string) string) string {
	text = redact(text)
	if cut := []rune(text); len(cut) > gateText {
		return string(cut[:gateText]) + "…"
	}
	return text
}

// finalReply waits for the one answer of a package. of an error it keeps the first line, without the traceback.
func finalReply(ctx context.Context, invocation *plugin.Invocation) (json.RawMessage, error) {
	for {
		event, err := invocation.Next(ctx)
		if err == nil && event.Error != "" {
			reason, _, _ := strings.Cut(event.Error, "\n")
			err = errors.New(reason)
		}
		if err != nil || event.Final {
			return event.Data, err
		}
	}
}

// readDecision reads what a gate said. what is no decision has no verdict, which refuses the call.
func readDecision(data json.RawMessage, redact func(string) string) decision {
	var said struct {
		Decision  string          `json:"decision"`
		Arguments json.RawMessage `json:"arguments"`
		Text      string          `json:"text"`
		Shown     string          `json:"shown"`
		Asked     bool            `json:"asked"`
		Hidden    bool            `json:"hidden"`
		Rest      bool            `json:"rest"`
		Change    bool            `json:"change"`
		Prompt    string          `json:"prompt"`
	}
	if json.Unmarshal(data, &said) != nil || said.Prompt != "" && (said.Decision != "stop" || !said.Asked) {
		return decision{}
	}
	return decision{Verdict: said.Decision, Arguments: said.Arguments, Text: bounded(said.Text, redact), Shown: bounded(said.Shown, redact), Asked: said.Asked, Hidden: said.Hidden, Rest: said.Rest, Change: said.Change, Prompt: strings.TrimSpace(redact(said.Prompt))}
}
