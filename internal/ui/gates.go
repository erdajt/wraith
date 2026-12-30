package ui

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/contextual"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/session"
)

// gateRounds is how many versions of the arguments of one call may be put before the gates.
const gateRounds = 4

// gateEdits is how often the user may change one call. it ends a gate that says so without end, not a person.
const gateEdits = 64

// gateRestarts is how often a call goes back to its first gate because something changed under it.
const gateRestarts = 8

// refusalsInARow is how many answers in a row end a turn when all they asked for was refused without the user. nothing
// else would end one whose assistant asks for the same thing again and again.
const refusalsInARow = 4

// gate decides whether a call of the assistant runs. with no gate every call runs. decide is asked on the event
// loop and answers through settle, at once or whenever it is ready; its context ends when its answer is no longer
// waited for. a gate that was replaced has another revision.
type gate struct {
	name     string
	decide   func(ctx context.Context, call *pendingCall, settle func(decision, error) tea.Cmd) tea.Cmd
	revision string
}

// gateID tells one gate from another, and from what it was before it was replaced.
type gateID struct{ name, revision string }

// gateIDs lists the gates there are now for a call, in the order they are asked.
func (a *App) gateIDs(call *pendingCall) []gateID {
	gates := a.decides(call)
	ids := make([]gateID, len(gates))
	for i, g := range gates {
		ids[i] = gateID{g.name, g.revision}
	}
	return ids
}

// decision is what a gate says of a call: allow, deny, stop, which ends the turn too, or replace, which puts other
// arguments before every gate again. asked says that the user decided, and failed why a tool could not be called.
// change puts the text the user saved in the editor in place of the one the call would write.
// prompt is what the user said instead, and is sent once the turn has ended. hidden lets the call run without showing
// the assistant what it returns, and rest lets the turn wait for the user after it.
type decision struct {
	Verdict     string
	Arguments   json.RawMessage
	Text, Shown string
	Asked       bool
	Hidden      bool
	Rest        bool
	Change      bool
	Prompt      string
	edited      bool // by the user, who may do so as often as they like
	unfit       *unfitEdit
	status      string
	failed      error
}

// refuses reports an answer after which the call does not run, whatever changes before it is acted on.
func (d decision) refuses() bool { return d.Verdict == "deny" || d.Verdict == "stop" }

// gating is how far a call has come with the gates it began with. asking is set while one has not answered, answer
// holds what it said until the conversation is free. invocation is the package's side of an open question. fitted says
// that a compaction that was due came before it.
type gating struct {
	asked, hidden bool
	rest          bool
	began         []gateID
	passed, round int
	restarts      int
	asking        context.Context
	cancel        context.CancelFunc
	answer        *decision
	closed        func()
	saved         *savedEdit
	text          *savedText
	unfit         *unfitEdit
	edits         int
	invocation    string
	fitted        bool
}

// withdraw ends an open question and forgets what the gates allowed.
func (g *gating) withdraw() {
	g.close()
	*g = gating{round: g.round, restarts: g.restarts, saved: g.saved, text: g.text, edits: g.edits, fitted: g.fitted}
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

// gated reports whether a call has a gate before it, or waits for the private values of a package. what the gates
// allowed holds for the gates, the tools and the private values it was asked with, and for no others.
func (a *App) gated(call *pendingCall) bool {
	g, now := &call.gating, a.gateIDs(call)
	if g.answer != nil {
		return true
	}
	if len(now) == 0 && g.began == nil {
		return a.pluginManifest.Standins != nil && !a.preparedNow(call)
	}
	return g.passed < len(now) || !slices.Equal(g.began, now) || !a.preparedNow(call)
}

// permitted reports whether what allowed a call that was made still does: the user, or the gates there are now.
func (a *App) permitted(call *pendingCall) bool {
	asked := call.gating.asked || call.made != nil && call.made.asked
	return asked || slices.Equal(call.gating.began, a.gateIDs(call))
}

// weighed reports whether a check decides on the next call by itself, without a question the user could answer instead.
func (a *App) weighed() bool {
	call := a.taken()
	return call != nil && call.gating.asking != nil && a.held == nil && a.popup == nil
}

// regate answers for gates that are not those the call began with. one that is gone cannot allow the call any more, so
// the call is refused. otherwise it begins again at the first.
func (a *App) regate(call *pendingCall) {
	now := a.gateIDs(call)
	if g := &call.gating; g.began == nil || slices.Equal(g.began, now) {
		return
	}
	for _, one := range call.gating.began {
		if !slices.ContainsFunc(now, func(id gateID) bool { return id.name == one.name }) {
			call.gating.close()
			call.gating.answer = refusal(call, "the "+one.name+" check is gone")
			return
		}
	}
	a.regateFor(call, "the checks changed")
}

// regateFor takes a call back to its first gate, or refuses it when that happened too often.
func (a *App) regateFor(call *pendingCall, why string) {
	if call.gating.began != nil {
		a.notice = why + " · the request is decided on again"
		call.gating.restarts++
	}
	call.gating.withdraw()
	if call.gating.restarts > gateRestarts {
		call.gating.answer = refusal(call, "the checks, the tools or the private values kept changing")
	}
}

// askGates puts a call before the gates it has not passed, one after the other, and runs it once all allowed it.
// what the user saved goes first: it takes the place of the call, whatever changed while they wrote it.
func (a *App) askGates(call *pendingCall) tea.Cmd {
	if d := call.gating.answer; d != nil && d.edited {
		return a.settleGate(call, *d)
	}
	refused := func() bool { return call.gating.answer != nil && call.gating.answer.refuses() }
	if !refused() {
		a.regate(call)
	}
	if !refused() && !a.preparedNow(call) {
		cmd, err := a.freshValues()
		if errors.Is(err, errValuesAsked) {
			return cmd
		}
		if a.provided.fresh = false; err != nil || !a.preparedNow(call) {
			if call.prepared == nil {
				call.gating.withdraw()
			} else {
				a.regateFor(call, "the tools or private values changed")
			}
			a.prepareCall(call)
			if err := cmp.Or(err, call.prepared.err); err != nil {
				call.gating.answer = a.unmade(call, err)
			}
		}
	}
	if call.gating.answer != nil {
		return a.settleGate(call, *call.gating.answer)
	}
	if call.gating.asking != nil {
		return nil
	}
	gates := a.decides(call)
	if call.gating.passed == len(gates) {
		return a.runCall()
	}

	call.gating.began = a.gateIDs(call)
	asked, owner := gates[call.gating.passed], a.conversation
	ctx, cancel := context.WithCancel(context.Background())
	call.gating.asking, call.gating.cancel = ctx, cancel
	return asked.decide(ctx, call, func(d decision, err error) tea.Cmd {
		return a.within(owner, func() tea.Cmd {
			if call.gating.asking != ctx {
				return nil
			}
			call.gating.close()
			switch {
			case err != nil || d.Verdict != "replace" || d.edited:
			case d.Change:
				d, err = a.takingText(call, d)
			case json.Valid(d.Arguments):
				d, err = a.replacing(call, d)
			}
			if call.gating.unfit = d.unfit; d.unfit != nil {
				a.notice = "edited request: " + d.unfit.Reason
				return a.runCall()
			}
			if err == nil || slices.Equal(call.gating.began, a.gateIDs(call)) {
				call.gating.answer = a.checked(asked.name, call, d, err)
			}
			return a.runCall()
		})
	})
}

// replacing takes over the arguments a gate puts in place of those of a call, with references for the private values in
// them. what the user changed themselves is tried with the settings and the values they were shown: when it cannot run
// the call stays as it was, and the gate is asked again with what is wrong.
func (a *App) replacing(call *pendingCall, d decision) (decision, error) {
	changed := call.Call
	changed.Arguments = d.Arguments
	changed, err := contextual.RedactCall(changed, a.Variables.Redact, a.Session.RunIDs())
	if !d.Asked {
		d.Arguments = changed.Arguments
		return d, err
	}

	if call.gating.edits++; call.gating.edits > gateEdits {
		return d, errors.New("its arguments were changed too often")
	}
	if err != nil {
		d.unfit = &unfitEdit{Reason: a.Variables.Redact(err.Error())}
		return d, nil
	}
	saved, err := a.saving(call, changed)
	if err != nil {
		d.unfit = &unfitEdit{Reason: a.Variables.Redact(err.Error()), Arguments: changed.Arguments}
		return d, nil
	}
	call.gating.saved, d.Arguments, d.edited = saved, changed.Arguments, true
	return d, nil
}

// checked is the answer of a gate as it is acted on: one that failed or is not valid refuses the call. only what runs
// as a job can be hidden, and a tool that says it keeps to it: an answer given in place is what the assistant reads.
func (a *App) checked(name string, call *pendingCall, d decision, err error) *decision {
	hides := d.Verdict == "allow" && a.hides(call.Name)
	switch {
	case err != nil && name == call.Name+" tool":
		return refusal(call, err.Error())
	case err != nil:
		return refusal(call, "the "+name+" check failed: "+err.Error())
	case d.Verdict == "replace" && !d.edited && json.Valid(d.Arguments) && call.gating.round+1 == gateRounds:
		return refusal(call, "its arguments were changed too often")
	case d.Hidden && !hides:
	case slices.Contains([]string{"allow", "deny", "stop"}, d.Verdict), d.Verdict == "replace" && json.Valid(d.Arguments):
		return &d
	}
	return refusal(call, "the "+name+" check gave no valid answer")
}

// hides reports whether what comes of a call can be kept from the assistant.
func (a *App) hides(name string) bool {
	definition, _ := a.packageTool(name)
	return !definition.Inline || definition.Hides
}

// unmade refuses a call that could not be prepared.
func (a *App) unmade(call *pendingCall, err error) *decision {
	d := refusal(call, err.Error())
	d.failed = err
	return d
}

// refusal refuses a call for a reason that is not a gate's own.
func refusal(call *pendingCall, why string) *decision {
	return &decision{Verdict: "deny", Text: "the call to " + call.Name + " was not made: " + why, Shown: call.Name + " · not made · " + why}
}

// settleGate acts on an answer. a refusal goes on to the model, so it waits like the reply of a tool does.
func (a *App) settleGate(call *pendingCall, d decision) tea.Cmd {
	switch d.Verdict {
	case "allow":
		call.gating.answer = nil
		call.gating.passed++
		call.gating.asked, call.gating.hidden = call.gating.asked || d.Asked, call.gating.hidden || d.Hidden
		call.gating.rest = call.gating.rest || d.Rest
		return a.runCall()
	case "replace":
		call.gating.answer = nil
		call.gating.round++
		if d.edited {
			call.gating.round = 0
		}
		by := "the " + call.gating.began[call.gating.passed].name + " check"
		if d.edited {
			by = "the user"
		}
		call.change(d.Arguments, by)
		return a.runCall()
	}
	if a.historyWork != nil || !a.canContinue() {
		return nil
	}
	return a.refuse(call, d)
}

// refuse answers a call that does not run.
func (a *App) refuse(call *pendingCall, d decision) tea.Cmd {
	a.passCall()
	return a.answerRefusal(call.Call, d)
}

// progressed notes that something of the last answer ran, or that the user decided on it.
func (a *App) progressed() { a.refused, a.moved = 0, true }

// answerRefusal tells the assistant that a call did not run. the turn goes on without it, or ends here with the calls
// behind it. a refused call counts toward the limit of the turn like one that ran, unless the user decided on it. the
// last call of an answer ends the turn when nothing of this answer and of those before it ran.
func (a *App) answerRefusal(call session.Call, d decision) tea.Cmd {
	a.unread = true
	if d.Text == "" {
		d.Text = "the call to " + call.Name + " was not made: it is not allowed"
	}
	if d.Asked {
		a.progressed()
	} else {
		a.toolCalls++
		if !a.moved && len(a.waitingCalls()) == 0 {
			a.refused++
		}
	}
	answer := session.Message{Role: "notice", Content: a.Variables.Redact(d.Text), Shown: a.Variables.Redact(d.Shown)}
	if d.failed != nil {
		answer = a.replyOf(call, a.Variables.Redact("the call was not made: "+d.failed.Error())).Message()
	}
	a.Session.Answer(call, answer)
	if d.Verdict == "stop" {
		a.stopAgent(map[bool]string{true: "decline", false: "gate"}[d.Asked])
	}
	status, _, _ := strings.Cut(cmp.Or(d.status, answer.Shown, a.Variables.Redact(d.Text)), "\n")
	a.persist(clean(status))
	switch {
	case d.Prompt != "":
		a.queued = append(a.queued, d.Prompt)
		return a.sendQueued()
	case a.agentStopped:
		return nil
	case a.refused >= refusalsInARow:
		a.refused = 0
		a.news(fmt.Sprintf("this turn ends here: everything your last %d answers asked for was refused. it continues when the user sends a prompt or a background job finishes.", refusalsInARow),
			fmt.Sprintf("the turn ended: everything the last %d answers asked for was refused · send a prompt or /retry to go on", refusalsInARow), "everything it asked for was refused · last: "+a.notice)
		return nil
	case !a.canContinue():
		a.owe()
		return nil
	}
	return a.continueEvidence()
}

// followed reports whether calls are put to the user, who sees what the turn does and can end it.
func (a *App) followed() bool {
	return a.plugins != nil && slices.ContainsFunc(a.plugins.Gates(), func(d plugin.AskedDefinition) bool { return d.Attended })
}

// sharesOwn reports whether the assistant is given what a command prints that the user runs by hand.
func (a *App) sharesOwn() bool {
	return a.plugins != nil && slices.ContainsFunc(a.plugins.Gates(), func(d plugin.AskedDefinition) bool { return d.Shares })
}

// leftAlone reports whether something else than the user decides on the assistant's requests, so nothing else should
// hold the turn up either. where nothing decides, nobody said so.
func (a *App) leftAlone() bool {
	return a.plugins != nil && len(a.plugins.Gates()) > 0 && !a.followed()
}

// startCall runs a call that passed its gates and is not answered in place.
func (a *App) startCall(call *pendingCall) tea.Cmd {
	if !a.preparedNow(call) {
		a.prepareCall(call)
	}
	if err := call.prepared.err; err != nil {
		return a.refuse(call, *a.unmade(call, err))
	}
	return a.startTool(call)
}

// unstarted answers a call that passed its gates and could not be launched. nobody is asked again: what is decided on
// now would not meet the other gates.
func (a *App) unstarted(call session.Call, asked bool, reason string) tea.Cmd {
	why := "the request did not start: " + reason
	return a.answerRefusal(call, decision{Verdict: "deny", Text: why + ".", Shown: why, Asked: asked})
}
