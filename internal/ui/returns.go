package ui

import (
	"cmp"
	"context"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/session"
)

// returnHook sees what a tool answered before any of it is saved or sent. with no hook the assistant is given every
// reply. pass is called on the event loop and answers through settle, at once or whenever it is ready, with the
// reply as it goes on and what it decided: allow; deny, which keeps the reply back and lets the turn go on; or stop,
// which keeps it back and ends the turn. its context ends when its answer is no longer waited for. a change to a file
// passes as the tool proposed it, and the last hook decides on it.
type returnHook struct {
	name string
	pass func(ctx context.Context, reply toolReplyMsg, settle func(toolReplyMsg, decision, error) tea.Cmd) tea.Cmd
}

// returning is how far the reply of a call has come with the hooks. asking is set while one of them has not
// answered, and closed takes what it has on screen away when its question is over. asked says that the user decided,
// and kept that the reply holds nothing any more of what the tool answered.
type returning struct {
	passed      int
	asking      context.Context
	cancel      context.CancelFunc
	closed      func()
	asked, kept bool
}

// close ends the question that is open.
func (r *returning) close() {
	cancel, closed := r.cancel, r.closed
	r.asking, r.cancel, r.closed = nil, nil, nil
	if cancel != nil {
		cancel()
	}
	if closed != nil {
		closed()
	}
}

// passReply hands a reply to the next hook. one that fails keeps the reply back: the call was made and is not made
// again, and nothing of what it answered is told.
func (a *App) passReply(call *toolCall, reply toolReplyMsg) tea.Cmd {
	hook := a.returns[call.returning.passed]
	ctx, cancel := context.WithCancel(context.Background())
	call.result, call.returning.asking, call.returning.cancel = &reply, ctx, cancel
	return hook.pass(ctx, reply, func(next toolReplyMsg, d decision, err error) tea.Cmd {
		return a.within(call.owner, func() tea.Cmd {
			if call.returning.asking != ctx {
				return nil
			}
			call.returning.close()
			call.returning.passed++
			call.returning.asked = call.returning.asked || d.Asked
			switch {
			case err != nil:
				d = decision{Verdict: "deny", Text: "the " + hook.name + " check failed: " + err.Error()}
			case d.Verdict == "stop":
				a.stopJobsOf(call, "decline")
				if r, ended := a.settledBy(reply); ended {
					a.settledRuns[r.ID] = true
				}
				a.passCall()
				a.stopAgent("decline")
				shown := a.Variables.Redact(d.Shown)
				a.unanswered(a.Variables.Redact(d.Text), shown, cmp.Or(d.status, shown))
				return nil
			case d.Verdict != "deny" && (d.Verdict != "allow" || next.evidence == nil):
				d = decision{Verdict: "deny", Text: "the " + hook.name + " check gave no valid answer"}
			}
			if d.Verdict == "deny" {
				next = keepBack(reply, d.Text)
				call.returning.passed, call.returning.kept = len(a.returns), true
			}
			next.call = call
			call.result = &next
			return a.finishCall(next)
		})
	})
}

// keepBack is a reply that names the call and why its answer is not told, and nothing else. a change the tool proposed
// is not made.
func keepBack(reply toolReplyMsg, why string) toolReplyMsg {
	told := "the call was made, but its reply was kept back"
	if reply.change != nil && !reply.change.settled {
		told += " and nothing was changed"
		reply.change = nil
	}
	e := reply.evidence
	reply.evidence, reply.read = &session.Evidence{ID: e.ID, Kind: e.Kind, Tool: e.Tool, Command: e.Command, Error: told + ": " + why}, nil
	return reply
}
