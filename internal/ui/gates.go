package ui

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/session"
)

// gateRounds is how many versions of the arguments of one call may be put before the gates.
const gateRounds = 4

// gate decides whether a call of the assistant runs. with no gate every call runs. decide is asked on the event
// loop and answers through settle, at once or whenever it is ready; its context ends when its answer is no longer
// waited for.
type gate struct {
	name   string
	decide func(ctx context.Context, call *pendingCall, settle func(decision, error) tea.Cmd) tea.Cmd
}

// decision is what a gate says of a call: allow; deny, which tells the model and lets the turn go on; stop, which
// tells the model and ends the turn; or replace, which puts other arguments before every gate again. asked says
// that the user decided, so the call does not count toward the limit of the turn. status is what the status line says
// of a refusal, which is what the row says unless it is set. failed is why a tool could not be called at all, which
// its row shows as a failed call.
type decision struct {
	Verdict     string
	Arguments   json.RawMessage
	Text, Shown string
	Asked       bool
	status      string
	failed      error
}

// refuses reports an answer after which the call does not run, whatever changes before it is acted on.
func (d decision) refuses() bool { return d.Verdict == "deny" || d.Verdict == "stop" }

// gating is how far a call has come with the gates. asking is set while one of them has not answered, and answer
// holds what it said until the conversation is free to act on it. closed takes what a gate has on screen away when
// its question is over, and launch is what a gate settled that the call runs.
type gating struct {
	passed, round int
	asking        context.Context
	cancel        context.CancelFunc
	answer        *decision
	closed        func()
	launch        *proposal
}

// withdraw ends an open question and forgets what the gates allowed.
func (g *gating) withdraw() {
	g.close()
	*g = gating{round: g.round}
}

// close ends the question that is open.
func (g *gating) close() {
	if g.cancel != nil {
		g.cancel()
	}
	closed := g.closed
	g.asking, g.cancel, g.closed = nil, nil, nil
	if closed != nil {
		closed()
	}
}

// gated reports whether a call has a gate before it. what the gates allowed holds for the tools and the private
// values they were asked with, and for no others.
func (a *App) gated(call *pendingCall) bool {
	return len(a.gates) > 0 && (call.gating.passed < len(a.gates) || !a.preparedNow(call))
}

// askGates puts a call before the gates it has not passed, one after the other, and runs it once all allowed it.
func (a *App) askGates(call *pendingCall) tea.Cmd {
	if d := call.gating.answer; d != nil && d.refuses() {
		return a.settleGate(call, *d)
	}
	if !a.preparedNow(call) {
		if call.gating.asking != nil || call.gating.passed > 0 {
			a.notice = "the tools or private values changed · the request is decided on again"
		}
		call.gating.withdraw()
		a.prepareCall(call)
		if err := call.prepared.err; err != nil {
			call.gating.answer = a.unmade(call, err)
		}
	}
	if call.gating.answer != nil {
		return a.settleGate(call, *call.gating.answer)
	}
	if call.gating.asking != nil {
		return nil
	}
	if call.gating.passed == len(a.gates) {
		return a.runCall()
	}

	asked, owner := a.gates[call.gating.passed], a.conversation
	ctx, cancel := context.WithCancel(context.Background())
	call.gating.asking, call.gating.cancel = ctx, cancel
	return asked.decide(ctx, call, func(d decision, err error) tea.Cmd {
		return a.within(owner, func() tea.Cmd {
			if call.gating.asking != ctx {
				return nil
			}
			call.gating.close()
			call.gating.answer = checked(asked.name, call, d, err)
			return a.runCall()
		})
	})
}

// checked is the answer of a gate as it is acted on: one that failed or is not valid refuses the call.
func checked(name string, call *pendingCall, d decision, err error) *decision {
	switch {
	case err != nil:
		return refusal(call, "the "+name+" check failed: "+err.Error())
	case d.Verdict == "replace" && json.Valid(d.Arguments) && call.gating.round+1 == gateRounds:
		return refusal(call, "its arguments were changed too often")
	case slices.Contains([]string{"allow", "deny", "stop"}, d.Verdict), d.Verdict == "replace" && json.Valid(d.Arguments):
		return &d
	}
	return refusal(call, "the "+name+" check gave no valid answer")
}

// unmade refuses a call that could not be prepared.
func (a *App) unmade(call *pendingCall, err error) *decision {
	d := refusal(call, err.Error())
	if a.toolOf(call.Name).label == "" {
		d.failed = err
	}
	return d
}

// refusal refuses a call for a reason that is not a gate's own.
func refusal(call *pendingCall, why string) *decision {
	return &decision{Verdict: "deny", Text: "the call to " + call.Name + " was not made: " + why}
}

// settleGate acts on an answer. a refusal goes on to the model, so it waits like the reply of a tool does.
func (a *App) settleGate(call *pendingCall, d decision) tea.Cmd {
	switch d.Verdict {
	case "allow":
		call.gating.answer = nil
		call.gating.passed++
		return a.runCall()
	case "replace":
		call.gating.answer = nil
		call.gating.round++
		call.Arguments, call.prepared = d.Arguments, nil
		return a.runCall()
	}
	if a.historyWork != nil || !a.canContinue() {
		return nil
	}
	return a.refuse(call, d)
}

// refuse answers a call that does not run. the turn goes on without it, or ends here with the calls behind it. a
// refused call counts toward the limit of the turn like one that ran, unless the user refused it.
func (a *App) refuse(call *pendingCall, d decision) tea.Cmd {
	if d.Text == "" {
		d.Text = "the call to " + call.Name + " was not made: it is not allowed"
	}
	a.passCall()
	if !d.Asked {
		a.toolCalls++
	}
	answer := session.Message{Role: "notice", Content: a.Variables.Redact(d.Text), Shown: a.Variables.Redact(d.Shown)}
	if d.failed != nil {
		answer = a.replyOf(call.Call, a.Variables.Redact("the call was not made: "+d.failed.Error())).Message()
	}
	answer.Call = &session.Call{ID: call.ID, Name: call.Name}
	a.Session.Add(answer)
	if d.Verdict == "stop" {
		a.stopAgent("decline")
	}
	a.persist(cmp.Or(d.status, answer.Shown, "the call to "+call.Name+" was not made"))
	if a.agentStopped {
		return nil
	}
	return a.continueEvidence()
}
