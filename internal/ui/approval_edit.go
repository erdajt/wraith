package ui

import (
	"encoding/json"
	"reflect"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/contextual"
	"github.com/erdajt/wraith/internal/plugin"
)

// userEdit is a request as the user saved it. they decided on it with that, so it is not put to them again as long as
// it still is what would run.
type userEdit struct {
	command    plugin.CommandData
	definition plugin.ToolDefinition
	arguments  string
	hide       bool
}

// editOf is what the user decides on when they save a request.
func editOf(p proposal) *userEdit {
	e := &userEdit{command: commandTuple(p), hide: p.HideOutput}
	if p.Extension != nil {
		e.definition, e.arguments = p.Extension.Definition, string(p.Extension.Arguments)
		e.command.Command = ""
	}
	return e
}

// editedBefore reports whether the user saved the request that waits as it stands.
func (a *App) editedBefore(p *proposal) bool {
	if p.call == nil || p.call.gating.edit == nil {
		return false
	}
	if p.Extension == nil && a.prepareProposal(p) != nil {
		return false
	}
	saved, now := *p.call.gating.edit, *editOf(*p)
	now.hide = saved.hide
	return reflect.DeepEqual(saved, now)
}

// runEdited runs a request the user saved in their editor. a command policy still sees it.
func (a *App) runEdited(p *proposal) tea.Cmd {
	p.HideOutput, p.policyEdited = p.call.gating.edit.hide, p.Extension == nil
	if p.Extension == nil {
		p.Source += "-edited"
		p.launch.Source = p.Source
	}
	return a.runPending(true)
}

// editable is a request as the editor shows it: with references, since what is saved passes every gate again.
func (a *App) editable(p *proposal) string {
	if p.Extension == nil {
		return p.Command
	}
	return pretty(p.Extension.asked)
}

// saveRequest puts what the user saved in place of what the call asked for. it reports false when it cannot run.
func (a *App) saveRequest(text string) (tea.Cmd, bool) {
	p := *a.proposal
	call := p.call.Call
	if p.Extension != nil {
		call.Arguments = json.RawMessage(text)
	} else {
		var fields map[string]any
		if err := json.Unmarshal(call.Arguments, &fields); err != nil {
			a.notice = "edited command: " + err.Error()
			return nil, false
		}
		fields["command"] = strings.TrimSpace(text)
		call.Arguments, _ = json.Marshal(fields)
	}

	hidden, err := contextual.RedactCall(call, p.Variables.Redact, a.Session.RunIDs())
	if err == nil && p.Extension != nil {
		extension := *p.Extension
		p.Extension = &extension
		p.Extension.Arguments, err = resolveToolArguments(hidden.Arguments, p.Variables, extension.Schema, extension.Definition.FreeText)
	} else if err == nil {
		request, invalid := contextual.Command(hidden)
		if err = invalid; err == nil {
			p.Command, p.prepared = request.Command, false
			err = a.prepareProposal(&p)
		}
	}
	if err != nil {
		a.notice = "edited request: " + a.Variables.Redact(err.Error())
		return nil, false
	}
	p.call.gating.edit = editOf(p)
	return p.settle(decision{Verdict: "replace", Arguments: hidden.Arguments, Asked: true, edited: true}, nil), true
}
