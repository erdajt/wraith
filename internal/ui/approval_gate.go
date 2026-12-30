package ui

import (
	"context"
	"errors"
	"slices"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/plugin"
)

// approval is the gate that puts a call to whoever decides in the current mode: the user, the check of auto mode or
// nobody. a tool that asks for no approval passes. one answered in place that asks for it needs a package that decides.
func (a *App) approval(_ context.Context, call *pendingCall, settle func(decision, error) tea.Cmd) tea.Cmd {
	t := a.toolOf(call.Name)
	if t.free {
		return settle(decision{Verdict: "allow"}, nil)
	} else if t.run != nil {
		return settle(decision{}, errors.New("it needs an approval package"))
	}
	p, err := t.propose(call)
	if err != nil {
		return settle(decision{}, err)
	}
	p.call, p.settle = call, settle
	call.gating.closed = func() {
		a.dropRequest()
		a.dropHeld()
	}
	a.proposal = p
	return t.ask()
}

// followed reports whether calls are put to the user, who sees what the turn does and can end it.
func (a *App) followed() bool {
	if len(a.gates) > 0 {
		return a.mode() == "manual"
	}
	return a.plugins != nil && slices.ContainsFunc(a.plugins.Gates(), func(d plugin.AskedDefinition) bool { return d.Attended })
}

// sharesOwn reports whether the assistant is given what a command prints that the user runs by hand.
func (a *App) sharesOwn() bool {
	if len(a.gates) > 0 {
		return a.protocol() == "agent" || a.Config.Execution.Shares()
	}
	return a.plugins != nil && slices.ContainsFunc(a.plugins.Gates(), func(d plugin.AskedDefinition) bool { return d.Shares })
}

// leftAlone reports whether something else than the user decides on the assistant's requests, so nothing else should
// hold the turn up either. where nothing decides, nobody said so.
func (a *App) leftAlone() bool {
	if len(a.gates) > 0 {
		return a.mode() == "auto" || a.mode() == "dangerous"
	}
	return a.plugins != nil && len(a.plugins.Gates()) > 0 && !a.followed()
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
	t := a.toolOf(call.Name)
	p, asked := call.gating.launch, call.gating.launch != nil
	if asked && p.Extension == nil && (p.policyRuntime != a.plugins || p.policyHooks != a.commandHooks()) {
		a.regateFor(call, "the command policy changed")
		return a.askGates(call)
	}
	if !asked {
		if !a.preparedNow(call) {
			a.prepareCall(call)
		}
		err := call.prepared.err
		if err == nil {
			p, err = t.propose(call)
		}
		if err != nil {
			return a.refuse(call, *a.unmade(call, err))
		}
	}
	p.HideOutput = p.HideOutput || call.gating.hidden
	a.passCall()
	return t.start(p, asked)
}

// unstarted answers a call that passed its gates and could not be launched. nobody is asked again: what is decided on now
// would not meet the other gates.
func (a *App) unstarted(p proposal, reason string) tea.Cmd {
	a.dropRequest()
	why := "the request did not start: " + reason
	return a.answerRefusal(p.answers, decision{Verdict: "deny", Text: why + ".", Shown: why, Asked: !p.unasked()})
}

// commandQuestion asks about the pending request, whether it runs a command or a tool.
func (a *App) commandQuestion(label, row string, open func() tea.Cmd) *question {
	return &question{
		owner: "command", label: label, row: row, open: open, settled: []string{"run", "run-hidden"}, whole: true,
		answer:  func(_ *menu, choice string) tea.Cmd { return a.approvalAction(choice) },
		decline: a.declineRequest,
	}
}

// declineRequest declines the pending request and leaves its dialog.
func (a *App) declineRequest() tea.Cmd {
	a.declineCommand()
	a.popup = nil
	return nil
}

// dropRequest closes the pending request with everything open on screen for it.
func (a *App) dropRequest() {
	if a.policyCancel != nil {
		a.policyCancel()
		a.policyCancel = nil
	}
	a.closeQuestion("command")
	a.proposal = nil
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
