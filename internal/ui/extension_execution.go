package ui

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/runner"
	"github.com/erdajt/wraith/internal/session"
)

// delegatedTimeout is the longest an invocation may stay open.
const delegatedTimeout = 24 * time.Hour

// delegatedText writes a delegated task's text reply as the report it is, not as a json string.
func delegatedText(record runner.Record, data json.RawMessage) []byte {
	var text string
	if record.Delegated && json.Unmarshal(data, &text) == nil {
		return []byte(text)
	}
	return data
}

// startTool starts the job of a call to a tool of a package, with what the call was decided on.
func (a *App) startTool(call *pendingCall) tea.Cmd {
	prepared, definition := call.prepared, call.prepared.definition
	timeout := prepared.timeout
	if definition.Background {
		timeout = delegatedTimeout
	}
	record := runner.Record{
		ID: session.ID(), CallID: call.ID, CallName: call.Name, Changed: call.changed(), Session: a.Session.ID, Generation: a.turn(),
		Command: call.Name + " " + string(prepared.arguments), Directory: a.Directory, Source: "extension:" + call.Name,
		Background: true, Agent: true, AgentRequested: true, Detached: definition.Background, Delegated: definition.Background,
		OutputHidden: call.gating.hidden, ShareOutput: !call.gating.hidden,
		CaptureLimit: a.Config.Execution.CaptureBytes, TailLimit: a.Config.Execution.TailBytes,
	}
	asked := call.gating.asked
	a.passCall()
	a.jobs.SetLimit(a.Config.Execution.MaxJobs)
	err := a.jobs.StartTask(context.Background(), record, timeout, func(ctx context.Context, output io.Writer) error {
		request, err := toolInput(map[string]any{"arguments": prepared.arguments, "job_id": record.ID, "directory": record.Directory}, prepared.state)
		if err != nil {
			return err
		}
		invocation, err := prepared.runtime.BeginInvocation(ctx, plugin.InvocationRequest{Binding: definition.Binding("run"), Data: request, Timeout: timeout, Values: &prepared.variables})
		if err != nil {
			return err
		}
		defer invocation.Close()
		for {
			event, err := invocation.Next(ctx)
			if err != nil {
				return err
			}
			if event.Error != "" {
				return errors.New(event.Error)
			}
			if _, err = output.Write(append(delegatedText(record, event.Data), '\n')); err != nil {
				return err
			}
			if event.Final {
				return nil
			}
		}
	})
	if err != nil {
		return a.unstarted(call.Call, asked, err.Error())
	}
	return a.acceptJob(record, !asked)
}
