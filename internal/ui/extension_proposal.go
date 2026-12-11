package ui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/modeltool"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/runner"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/variables"
)

type extensionProposal struct {
	Runtime    *plugin.Runtime
	Definition plugin.ToolDefinition
	Schema     *modeltool.Schema
	Arguments  json.RawMessage
}

// proposeExtension freezes a tool definition, validated arguments and private substitutions for approval.
func (a *App) proposeExtension(name string, arguments json.RawMessage) tea.Cmd {
	return a.proposeTool(name, arguments, false, "")
}

// proposeTool proposes a tool call. cleared says auto mode's check let it run unasked; concern is what that
// check told the user when it did not.
func (a *App) proposeTool(name string, arguments json.RawMessage, cleared bool, concern string) tea.Cmd {
	if a.plugins == nil || a.busy || a.demo || a.protocol() != "agent" {
		a.notice = "extension tools require an idle agent conversation"
		return nil
	}
	if a.outOfSteps() {
		a.overBudget("requested tool call")
		return nil
	}
	manifest := a.plugins.Manifest()
	definitions := manifest.Tools
	index := slices.IndexFunc(definitions, func(d plugin.ToolDefinition) bool { return d.Name == name })
	if index < 0 {
		a.unanswered("the tool call was not made: no tool named "+name+" is available now.", "", "extension tool is unavailable: "+name)
		return nil
	}
	definition := definitions[index]
	schema, err := manifest.ToolCatalog.Schema(name)
	if err == nil {
		err = schema.Validate(arguments)
	}
	if err != nil {
		a.unanswered("the tool call was not made: its arguments do not fit the tool: "+err.Error(), "", "extension arguments: "+err.Error())
		return nil
	}
	if err = a.refreshVariables(); err != nil {
		a.notice = err.Error()
		return nil
	}
	resolved, err := resolveToolArguments(arguments, a.Variables, schema, definition.FreeText)
	if err != nil {
		a.notice = "extension arguments: " + err.Error()
		return nil
	}
	timeout, err := time.ParseDuration(a.Config.Execution.CommandTimeout)
	if err != nil {
		a.notice = err.Error()
		return nil
	}
	if a.generation == "" {
		a.generation = session.ID()
	}
	if definition.Background {
		timeout = delegatedTimeout
	}
	p := proposal{
		Command: name, Source: "extension:" + name, Reason: definition.Description, Continue: true, Background: true, prepared: true,
		Variables: a.Variables, timeout: timeout,
		Extension: &extensionProposal{Runtime: a.plugins, Definition: definition, Schema: schema, Arguments: resolved},
		launch:    runner.Record{ID: session.ID(), Session: a.Session.ID, Generation: a.generation, Directory: a.Directory, Source: "extension:" + name, Background: true, Agent: true, AgentRequested: true, Detached: definition.Background, Delegated: definition.Background, ShareOutput: true, CaptureLimit: a.Config.Execution.CaptureBytes, TailLimit: a.Config.Execution.TailBytes},
	}
	p.judged, p.concern = cleared || concern != "", concern
	if definition.Approval == "none" || a.dangerous || cleared {
		return a.runExtension(p)
	}
	return a.showExtensionApproval(p)
}

// unasked reports whether a tool runs without an approval dialog.
func (a *App) unasked(name string) bool {
	if a.plugins == nil {
		return false
	}
	return slices.ContainsFunc(a.plugins.Manifest().Tools, func(d plugin.ToolDefinition) bool { return d.Name == name && d.Approval == "none" })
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

// showExtensionApproval presents concrete arguments without displaying the internal action protocol.
func (a *App) showExtensionApproval(p proposal) tea.Cmd {
	var pretty bytes.Buffer
	_ = json.Indent(&pretty, p.Extension.Arguments, "", "  ")
	p.Resolved = p.Extension.Definition.Name + "\n" + pretty.String()
	a.proposal = &p
	a.popup = &menu{Kind: "approval", Title: a.asker("approve extension tool"), Items: []item{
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
		a.showText("command-preview", "extension request", fmt.Sprintf("%s\n\nreason: %s\nowner: %s\nworking directory: %s\ntimeout: %s", p.Resolved, p.Reason, p.Extension.Definition.Owner, p.launch.Directory, p.timeout))
		a.popup.Hints = "esc returns to approval"
	case "cancel":
		a.declineCommand()
	}
	return nil
}
