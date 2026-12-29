package ui

import (
	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/contextual"
)

// commandTool runs the shell commands the assistant asks for. a compaction that is due comes before the question
// about one, since its output has to fit.
func (a *App) commandTool() tool {
	return tool{offer: contextual.CommandOffer(), label: "requested command", prepare: prepareCommand, propose: proposeCommand, ask: a.settleContext, start: a.startCommand}
}

// prepareCommand checks a request. its private values stay references until the command is approved.
func prepareCommand(call *pendingCall, _ *preparedCall) error {
	_, err := contextual.Command(call.Call)
	return err
}

// proposeCommand is the command a call asks for.
func proposeCommand(call *pendingCall) (*proposal, error) {
	request, err := contextual.Command(call.Call)
	if err != nil {
		return nil, err
	}
	return &proposal{answers: call.Call, Command: request.Command, Reason: request.Reason, Title: request.Title, Text: request.Command, Language: "sh", Source: "model", Continue: true, Background: request.Background, Notify: request.Notify}, nil
}

// startCommand launches a command. one nobody was asked about, or whose policy changed since, meets the policy first.
func (a *App) startCommand(p *proposal, asked bool) tea.Cmd {
	switch {
	case !asked:
		a.proposal = p
		return a.runUnasked()
	case p.policyRuntime != a.plugins || p.policyHooks != a.commandHooks():
		return a.checkCommandPolicy(*p, "preview", false)
	}
	return a.launchApproved(*p)
}
