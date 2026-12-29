package ui

import (
	"context"

	tea "github.com/charmbracelet/bubbletea"
)

// fileRead names the file a reply holds. settle is set while the user is asked whether the assistant is given it.
type fileRead struct {
	Path   string `json:"path"`
	settle func(decision) tea.Cmd
}

// wanted returns the read of a file that waits for the user's answer in this conversation.
func (a *App) wanted() *fileRead {
	if call := a.made(); call != nil && call.result != nil && call.result.read != nil && call.result.read.settle != nil {
		return call.result.read
	}
	return nil
}

// readAsks says whether the user decides before the assistant is given a file a tool read for it. they do
// wherever nothing is shared unasked: in manual and blocks mode, and in auto mode once they turned sharing off.
// dangerous mode asks nobody, and a turn the user allowed to read asks no more.
func (a *App) readAsks() bool {
	if a.dangerous || a.Config.Execution.Shares() {
		return false
	}
	return a.readsAllowed == "" || a.readsAllowed != a.generation
}

// shareRead is the hook that puts what a tool read of a file to whoever decides whether the assistant gets it:
// nobody, or the user. the tool has read the file already and its reply waits, so nothing of the file has left the
// workspace before the answer.
func (a *App) shareRead(_ context.Context, reply toolReplyMsg, settle func(toolReplyMsg, decision, error) tea.Cmd) tea.Cmd {
	r := reply.read
	if r == nil || !a.readAsks() {
		return settle(reply, decision{Verdict: "allow"}, nil)
	}
	r.settle = func(d decision) tea.Cmd {
		r.settle = nil
		return settle(reply, d, nil)
	}
	a.made().returning.closed = func() {
		r.settle = nil
		a.closeQuestion("read")
	}
	return a.propose(a.readQuestion(r, a.Variables.Redact(reply.evidence.Message().Activity().Headline)))
}

// readQuestion asks whether the assistant is given what a tool read of a file.
func (a *App) readQuestion(r *fileRead, row string) *question {
	q := &question{
		owner: "read", label: "file read", row: row, decline: a.declineRead, settled: []string{"allow", "turn"}, whole: true,
		answer: func(_ *menu, choice string) tea.Cmd { return a.readAction(choice) },
	}
	q.open = func() tea.Cmd {
		a.popup = &menu{Kind: "read", Title: a.asker("file read · " + a.Variables.Redact(a.pathShown(r.Path))), Asks: q, Items: []item{
			{"allow", "allow", "give the assistant what the tool read"},
			{"allow reads for the rest of this turn", "turn", "ask no more until the turn ends"},
			{"view what it would read", "view", "see the text before it is shared"},
			{"reject", "cancel", "share nothing and stop this agent turn"},
		}}
		a.cautious()
		return nil
	}
	return q
}

// readAction acts on the user's answer about a file the assistant asks to read.
func (a *App) readAction(action string) tea.Cmd {
	r := a.wanted()
	if r == nil {
		a.popup = nil
		return nil
	}
	switch action {
	case "allow", "turn":
		if a.admission != nil {
			a.notice = "a new prompt is waiting · retry or cancel it before deciding"
			return nil
		}
		if action == "turn" {
			a.readsAllowed = a.generation
		}
		return r.settle(decision{Verdict: "allow", Asked: true})
	case "view":
		a.showPreview("read-preview", "what the assistant would read · "+a.Variables.Redact(a.pathShown(r.Path)), a.Variables.Redact(a.made().result.evidence.Output))
		a.popup.Hints = "esc returns to the question"
	case "cancel":
		return a.declineRead()
	}
	return nil
}

// declineRead shares nothing of the file, ends the turn that asked to read it and tells the model.
func (a *App) declineRead() tea.Cmd {
	r := a.wanted()
	if r == nil {
		a.popup = nil
		return nil
	}
	what := "the read of " + a.pathShown(r.Path)
	return r.settle(decision{Verdict: "stop", Text: "the user declined " + what + "; you were given nothing of the file.", Shown: "you declined " + what, Asked: true})
}
