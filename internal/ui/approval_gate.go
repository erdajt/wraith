package ui

import (
	"context"
	"slices"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/contextual"
	"github.com/erdajt/wraith/internal/runner"
	"github.com/erdajt/wraith/internal/session"
)

// approval is the gate that puts a call to whoever decides in the current mode: the user, the check of auto mode or
// nobody. a tool answered in place and one that asks for no approval pass. a compaction that is due comes before
// the question about a command.
func (a *App) approval(_ context.Context, call *pendingCall, settle func(decision, error) tea.Cmd) tea.Cmd {
	command := call.Name == contextual.CommandTool
	if definition := call.prepared.definition; !command && (definition.Inline || definition.Approval == "none") {
		return settle(decision{Verdict: "allow"}, nil)
	}
	p, err := a.proposalOf(call)
	if err != nil {
		return settle(decision{}, err)
	}
	p.call, p.settle = call, settle
	call.gating.closed = a.dropRequest
	a.proposal = p
	if command {
		return a.settleContext()
	}
	return a.offer()
}

// proposalOf is what a prepared call would run.
func (a *App) proposalOf(call *pendingCall) (*proposal, error) {
	if call.Name == contextual.CommandTool {
		request, err := contextual.Command(call.Call)
		if err != nil {
			return nil, err
		}
		return &proposal{answers: call.Call, Command: request.Command, Reason: request.Reason, Title: request.Title, Text: request.Command, Language: "sh", Source: "model", Continue: true, Background: request.Background, Notify: request.Notify}, nil
	}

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

// allow lets the call of a request run as the request stands: with the edit, the hidden output and the changes of
// a command policy it was decided with.
func (a *App) allow(p proposal) tea.Cmd {
	settle := p.settle
	launch := p
	launch.call, launch.settle = nil, nil
	p.call.gating.launch = &launch
	return settle(decision{Verdict: "allow"}, nil)
}

// startCall runs a call that passed its gates and is not answered in place: the request that was decided on, or
// what the call asks for where nobody had to be asked.
func (a *App) startCall(call *pendingCall) tea.Cmd {
	p, asked := call.gating.launch, call.gating.launch != nil
	if !asked {
		if !a.preparedNow(call) {
			a.prepareCall(call)
		}
		err := call.prepared.err
		if err == nil {
			p, err = a.proposalOf(call)
		}
		if err != nil {
			return a.refuse(call, *unmade(call, err))
		}
	}
	a.passCall()
	switch {
	case p.Extension != nil:
		return a.runExtension(*p)
	case !asked:
		a.proposal = p
		return a.runUnasked()
	case p.policyRuntime != a.plugins || p.policyHooks != a.commandHooks():
		return a.checkCommandPolicy(*p, "preview", false)
	}
	return a.launchApproved(*p)
}

// decides reports whether a dialog belongs to a request that is being decided on.
func (m *menu) decides() bool {
	return m != nil && slices.Contains([]string{"approval", "command-preview", "modify-command", "command-policy"}, m.Kind)
}

// dropRequest closes the pending request with everything open on screen for it.
func (a *App) dropRequest() {
	if a.policyCancel != nil {
		a.policyCancel()
		a.policyCancel = nil
	}
	if a.popup.decides() {
		a.popup = nil
	}
	a.proposal = nil
	a.dropHeld()
}

// notRun tells the model what became of a request that could not run, for a reason that is not the user's.
func (a *App) notRun(p *proposal, what, reason string) tea.Cmd {
	why, shown, notice := "the request "+what+": "+reason+".", "the request did not run: "+reason, a.notice
	if p.settle == nil {
		a.proposal = nil
		a.unanswered(why, shown, notice)
		return nil
	}
	return p.settle(decision{Verdict: "deny", Text: why, Shown: shown}, nil)
}
