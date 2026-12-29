package ui

import (
	"context"
	"slices"

	tea "github.com/charmbracelet/bubbletea"
)

// approval is the gate that puts a call to whoever decides in the current mode: the user, the check of auto mode or
// nobody. a tool answered in place and one that asks for no approval pass.
func (a *App) approval(_ context.Context, call *pendingCall, settle func(decision, error) tea.Cmd) tea.Cmd {
	t := a.toolOf(call.Name)
	if t.run != nil || t.free {
		return settle(decision{Verdict: "allow"}, nil)
	}
	p, err := t.propose(call)
	if err != nil {
		return settle(decision{}, err)
	}
	p.call, p.settle = call, settle
	call.gating.closed = a.dropRequest
	a.proposal = p
	return t.ask()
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
	a.passCall()
	return t.start(p, asked)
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
