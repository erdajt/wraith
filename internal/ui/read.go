package ui

import (
	tea "github.com/charmbracelet/bubbletea"
)

type fileRead struct {
	Path    string `json:"path"`
	asks    bool
	settled bool
}

// wanted returns the read of a file that waits for the user's answer in this conversation.
func (a *App) wanted() *fileRead {
	if a.made() == nil || a.made().result == nil {
		return nil
	}
	return a.made().result.read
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

// offerRead takes what a tool read of a file to whoever decides whether the assistant gets it: nobody, or the
// user. the tool has read the file already and its reply waits here, so nothing of the file has left the
// workspace before the answer.
func (a *App) offerRead(result toolReplyMsg) tea.Cmd {
	r := result.read
	if !a.readAsks() {
		r.settled = true
		return a.finishCall(result)
	}
	r.asks = true
	a.made().result = &result
	return a.propose("file read", a.Variables.Redact(result.evidence.Message().Activity().Headline), func() tea.Cmd {
		a.readDialog(r)
		a.cautious()
		return nil
	})
}

// readDialog opens the question about a file the assistant asks to read.
func (a *App) readDialog(r *fileRead) {
	a.popup = &menu{Kind: "read", Title: a.asker("file read · " + a.Variables.Redact(a.pathShown(r.Path))), Items: []item{
		{"allow", "allow", "give the assistant what the tool read"},
		{"allow reads for the rest of this turn", "turn", "ask no more until the turn ends"},
		{"view what it would read", "view", "see the text before it is shared"},
		{"reject", "cancel", "share nothing and stop this agent turn"},
	}}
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
		a.popup, r.settled = nil, true
		return a.finishCall(*a.made().result)
	case "view":
		a.showPreview("read-preview", "what the assistant would read · "+a.Variables.Redact(a.pathShown(r.Path)), a.Variables.Redact(a.made().result.evidence.Output))
		a.popup.Hints = "esc returns to the question"
	case "cancel":
		a.declineRead()
	}
	return nil
}

// declineRead shares nothing of the file, ends the turn that asked to read it and tells the model.
func (a *App) declineRead() {
	what := "the read"
	if r := a.wanted(); r != nil {
		what = "the read of " + a.Variables.Redact(a.pathShown(r.Path))
	}
	a.popup = nil
	a.stopAgent("decline")
	a.unanswered("the user declined "+what+"; you were given nothing of the file.", "you declined "+what, "read declined")
}
