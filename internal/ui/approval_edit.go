package ui

import (
	"encoding/json"
	"reflect"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/contextual"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/session"
)

// userEdit is a request as the user saved it. they decided on it with that, so it is not put to them again as long as
// it still is what would run.
type userEdit struct {
	command    plugin.CommandData
	definition plugin.ToolDefinition
	arguments  string
	notify     bool
	detached   bool
	hide       bool
}

// editOf is what the user decides on when they save a request.
func editOf(p proposal) *userEdit {
	e := &userEdit{command: commandTuple(p), notify: p.launch.Notify, detached: p.launch.Detached, hide: p.HideOutput}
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
	p.HideOutput = p.call.gating.edit.hide
	if p.Extension == nil {
		p.Source += "-edited"
		p.launch.Source = p.Source
	}
	return a.runPending(true)
}

// editable is a request as the editor shows it. one of a call has references, since what is saved passes every gate.
func (a *App) editable(p *proposal) string {
	switch {
	case p.settle == nil:
		return p.Resolved
	case p.Extension == nil:
		return p.Command
	}
	return pretty(p.Extension.asked)
}

// savedCall is a call with the text the user saved in place of its command or its arguments, and with references.
func (a *App) savedCall(p proposal, text string) (session.Call, error) {
	call := p.call.Call
	if p.Extension != nil {
		call.Arguments = json.RawMessage(text)
	} else {
		var fields map[string]any
		if err := json.Unmarshal(call.Arguments, &fields); err != nil {
			return call, err
		}
		fields["command"] = strings.TrimSpace(text)
		call.Arguments, _ = json.Marshal(fields)
	}
	return contextual.RedactCall(call, p.Variables.Redact, a.Session.RunIDs())
}

// saveRequest puts what the user saved in place of what the call asked for. it reports false when it cannot run.
func (a *App) saveRequest(text string) (tea.Cmd, bool) {
	p := *a.proposal
	hidden, err := a.savedCall(p, text)
	if err == nil && p.Extension != nil {
		extension := *p.Extension
		p.Extension = &extension
		p.Extension.Arguments, err = resolveToolArguments(hidden.Arguments, p.Variables, extension.Schema, extension.Definition.FreeText)
	} else if err == nil {
		request, invalid := contextual.Command(hidden)
		if err = invalid; err == nil {
			p.Command, p.Background, p.Notify, p.prepared = request.Command, request.Background, request.Notify, false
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
