package ui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/contextual"
	"github.com/erdajt/wraith/internal/plugin"
)

// gateReplyMsg is what a gate of a package said, or why it said nothing.
type gateReplyMsg struct {
	settle   func(decision, error) tea.Cmd
	decision decision
	err      error
}

// commandDetails is what a command would run with, as a gate is shown it.
type commandDetails struct {
	Kind       string `json:"kind"`
	Text       string `json:"text"`
	Directory  string `json:"directory"`
	Shell      string `json:"shell"`
	Timeout    string `json:"timeout"`
	Background bool   `json:"background"`
}

// gateData is a call as a gate of a package sees it. private values are references: what a gate is told may leave the
// program, and what it answers goes to the assistant.
type gateData struct {
	ID        string          `json:"id"`
	Tool      string          `json:"tool"`
	Arguments json.RawMessage `json:"arguments"`
	Session   string          `json:"session"`
	Directory string          `json:"directory"`
	Details   *commandDetails `json:"details,omitempty"`
}

// decides lists the gates a call has to pass: those of packages, then those of the workspace.
func (a *App) decides() []gate {
	var all []gate
	if a.plugins != nil {
		for _, definition := range a.plugins.Gates() {
			all = append(all, a.packageGate(a.plugins, definition))
		}
	}
	return append(all, a.gates...)
}

// packageGate asks a package. one that was loaded again is another gate, also when nothing in it changed.
func (a *App) packageGate(runtime *plugin.Runtime, definition plugin.GateDefinition) gate {
	return gate{
		name: definition.Name, revision: fmt.Sprintf("%p %s %d", runtime, definition.Lease, definition.Revision),
		decide: func(ctx context.Context, call *pendingCall, settle func(decision, error) tea.Cmd) tea.Cmd {
			data, err := a.gateData(call)
			if err != nil {
				return settle(decision{}, err)
			}
			invocation, err := runtime.BeginInvocation(ctx, plugin.InvocationRequest{Binding: definition.Binding(), Data: data})
			if err != nil {
				return settle(decision{}, err)
			}
			a.workers.Add(1)
			go func() {
				defer a.workers.Done()
				defer invocation.Close()
				m := gateReplyMsg{settle: settle}
				m.decision, m.err = gateReply(ctx, invocation)
				if ctx.Err() == nil {
					a.post(m)
				}
			}()
			return a.next()
		},
	}
}

// gateData shows a call to a package.
func (a *App) gateData(call *pendingCall) ([]byte, error) {
	hidden, err := contextual.RedactCall(call.Call, a.Variables.Redact, a.Session.RunIDs())
	if err != nil {
		return nil, errors.New("its private values could not be hidden")
	}
	data := gateData{ID: call.ID, Tool: call.Name, Arguments: hidden.Arguments, Session: a.Session.ID, Directory: a.Variables.Redact(call.prepared.directory)}
	if call.Name == contextual.CommandTool {
		request, err := contextual.Command(hidden)
		if err != nil {
			return nil, err
		}
		data.Details = &commandDetails{"command", request.Command, data.Directory, a.Variables.Redact(call.prepared.shell), call.prepared.timeout.String(), request.Background}
	}
	return json.Marshal(data)
}

// gateText bounds what a gate says to the assistant and on the row, in characters.
const gateText = 2000

// bounded cuts a text a package wrote.
func bounded(text string) string {
	if cut := []rune(text); len(cut) > gateText {
		return string(cut[:gateText]) + "…"
	}
	return text
}

// gateReply waits for the one answer of a gate.
func gateReply(ctx context.Context, invocation *plugin.Invocation) (decision, error) {
	for {
		event, err := invocation.Next(ctx)
		if err == nil && event.Error != "" {
			err = errors.New(event.Error)
		}
		if err != nil {
			return decision{}, err
		}
		if !event.Final {
			continue
		}
		var said struct {
			Decision  string          `json:"decision"`
			Arguments json.RawMessage `json:"arguments"`
			Text      string          `json:"text"`
			Shown     string          `json:"shown"`
			Asked     bool            `json:"asked"`
		}
		if err := json.Unmarshal(event.Data, &said); err != nil {
			return decision{}, nil
		}
		return decision{Verdict: said.Decision, Arguments: said.Arguments, Text: bounded(said.Text), Shown: bounded(said.Shown), Asked: said.Asked}, nil
	}
}
