package ui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/modeltool"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/runner"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/variables"
)

// extensionProposal is a tool call to be decided on. arguments hold the private values it runs with, asked names them.
type extensionProposal struct {
	Runtime    *plugin.Runtime
	Definition plugin.ToolDefinition
	Schema     *modeltool.Schema
	Arguments  json.RawMessage
	asked      json.RawMessage
}

// resolveToolArguments expands string values without turning private data into JSON syntax or field names.
// a reference to a variable nobody set refuses the call, unless the tool takes free text: there it is text like
// any other and stays as written.
func resolveToolArguments(arguments json.RawMessage, snapshot variables.Snapshot, schema *modeltool.Schema, free bool) (json.RawMessage, error) {
	if err := schema.Validate(arguments); err != nil {
		return nil, err
	}
	encoded, err := modeltool.TransformArguments(arguments, func(value string) (string, error) {
		if _, err := snapshot.Validate(value, true); err != nil && !free {
			return "", err
		}
		resolved, _ := snapshot.Expand(value)
		return resolved, nil
	})
	if err == nil {
		err = schema.Validate(encoded)
	}
	return encoded, err
}

// proposeJob is the job a call to a tool of a package would start.
func (a *App) proposeJob(call *pendingCall) (*proposal, error) {
	definition := call.prepared.definition
	timeout, err := time.ParseDuration(a.Config.Execution.CommandTimeout)
	if err != nil {
		return nil, err
	}
	if definition.Background {
		timeout = delegatedTimeout
	}
	if a.generation == "" {
		a.generation = session.ID()
	}
	return &proposal{
		answers: call.Call, Command: call.Name, Source: "extension:" + call.Name, Reason: definition.Description, Continue: true, Background: true, prepared: true,
		Variables: call.prepared.variables, timeout: timeout,
		Extension: &extensionProposal{Runtime: call.prepared.runtime, Definition: definition, Schema: call.prepared.schema, Arguments: call.prepared.arguments, asked: call.Arguments},
		launch:    runner.Record{ID: session.ID(), CallID: call.ID, CallName: call.Name, Session: a.Session.ID, Generation: a.generation, Directory: a.Directory, Source: "extension:" + call.Name, Background: true, Agent: true, AgentRequested: true, Detached: definition.Background, Delegated: definition.Background, ShareOutput: true, CaptureLimit: a.Config.Execution.CaptureBytes, TailLimit: a.Config.Execution.TailBytes},
	}, nil
}

// showExtensionApproval presents concrete arguments without displaying the internal action protocol.
func (a *App) showExtensionApproval(p proposal) tea.Cmd {
	var pretty bytes.Buffer
	_ = json.Indent(&pretty, p.Extension.Arguments, "", "  ")
	p.Resolved = p.Extension.Definition.Name + "\n" + pretty.String()
	p.asked = true
	a.proposal = &p
	a.popup = &menu{Kind: "approval", Title: a.asker("approve extension tool"), Asks: a.commandQuestion("tool approval", "", a.approveProposal), Items: []item{
		{"run", "run", "execute and share bounded output"},
		{"run · hide output from agent", "run-hidden", "execute without sharing output"},
		{"edit arguments", "edit", "save valid json to execute once"},
		{"view full request", "view", "inspect the tool and complete arguments"},
		{"reject", "cancel", "stop this agent turn"},
	}}
	a.cautious()
	return nil
}

// extensionAction handles native approval decisions for a frozen local tool call.
func (a *App) extensionAction(action string) tea.Cmd {
	p := a.proposal
	switch action {
	case "run", "run-hidden":
		p.HideOutput = action == "run-hidden"
		return a.runExtension(*p)
	case "edit":
		var pretty bytes.Buffer
		_ = json.Indent(&pretty, p.Extension.Arguments, "", "  ")
		return a.editRequest("extension-tool", "json", pretty.String())
	case "view":
		a.showPreview("command-preview", "extension request", fmt.Sprintf("%s\n\nreason: %s\nowner: %s\nworking directory: %s\ntimeout: %s", p.Resolved, p.Reason, p.Extension.Definition.Owner, p.launch.Directory, p.timeout))
		a.popup.Hints = "esc returns to approval"
	case "cancel":
		a.declineCommand()
	}
	return nil
}
