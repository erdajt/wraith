package ui

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"

	"github.com/erdajt/wraith/internal/session"
)

// pendingCall is one call of the last answer that has not been handed on yet. the calls of an answer are taken
// up one at a time, in their order: only the first can be taken, and those behind it wait.
type pendingCall struct {
	session.Call
	taken    bool
	prepared *preparedCall
	gating   gating
	made     *toolCall
	room     int // for its reply, in bytes, as it was last worked out

	wanted    json.RawMessage // what the assistant asked for, once somebody changed it
	changedBy []string
}

// change puts other arguments in place of those of the call and keeps who did.
func (c *pendingCall) change(arguments json.RawMessage, by string) {
	if c.wanted == nil {
		c.wanted = c.Arguments
	}
	if !slices.Contains(c.changedBy, by) {
		c.changedBy = append(c.changedBy, by)
	}
	c.Arguments, c.prepared = arguments, nil
}

// changed names who changed what the call asks for, or nobody when it asks for what the assistant did.
func (c *pendingCall) changed() string {
	if c.wanted == nil || sameArguments(c.wanted, c.Arguments) {
		return ""
	}
	return strings.Join(c.changedBy, " and ")
}

// sameArguments compares arguments whatever their order and spacing.
func sameArguments(a, b json.RawMessage) bool {
	var one, two any
	return json.Unmarshal(a, &one) == nil && json.Unmarshal(b, &two) == nil && reflect.DeepEqual(one, two)
}

// queueCalls takes over the calls of an answer, the first of which the turn is at now.
func (a *App) queueCalls(calls []session.Call) *pendingCall {
	a.calls, a.moved, a.unread = nil, false, false
	for _, call := range calls {
		a.calls = append(a.calls, &pendingCall{Call: call})
	}
	if len(a.calls) == 0 {
		return nil
	}
	a.calls[0].taken = true
	return a.calls[0]
}

// taken returns the call the turn is at, until a job, an approval or a reply takes over from it.
func (c *conversation) taken() *pendingCall {
	if len(c.calls) == 0 || !c.calls[0].taken {
		return nil
	}
	return c.calls[0]
}

// made returns the call that is out to a tool answered in place, or whose reply waits to be stored.
func (c *conversation) made() *toolCall {
	if call := c.taken(); call != nil {
		return call.made
	}
	return nil
}

// waitingCalls returns the calls the turn has not come to.
func (c *conversation) waitingCalls() []*pendingCall {
	if c.taken() != nil {
		return c.calls[1:]
	}
	return c.calls
}

// passCall takes the current call out of the queue: something else answers for it from here on, or nothing does.
func (a *App) passCall() {
	if call := a.taken(); call != nil {
		a.cancelCall()
		call.gating.withdraw()
		a.calls = a.calls[1:]
	}
}

// dropCalls forgets every call of the last answer, for a conversation that goes on with something else.
func (a *App) dropCalls() {
	a.reconcileCall()
	a.passCall()
	a.calls = nil
}
