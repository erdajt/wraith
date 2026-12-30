package ui

import (
	"slices"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/session"
)

// delivery is something that ended beside the turn. its conversation is told once, under its id, when it is ready.
// tell reports whether the model is owed a call for it, and whether that starts a turn of its own. what the user asked
// for is answered also after they stopped the turn, and in a conversation that never had one.
type delivery struct {
	id     string
	ready  bool
	asked  bool
	tell   func(*session.Session) (wake, notified bool)
	forget func()
}

// due is everything that ended and is still kept for this conversation, in the order it is told.
func (a *App) due() []delivery {
	return append(a.commandResults(), a.packageResults()...)
}

// undelivered is the conversation as it reads once it is told what is due and ready. a stopped turn is not woken.
func (a *App) undelivered() (candidate session.Session, wake, notified bool) {
	candidate = a.Session.Clone()
	stopped := a.agentStopped
	for _, d := range a.due() {
		if !d.ready || slices.Contains(candidate.DeliveredRuns, d.id) {
			continue
		}
		candidate.DeliveredRuns = append(candidate.DeliveredRuns, d.id)
		owed, own := d.tell(&candidate)
		wake, notified, stopped = wake || owed, notified || own, stopped && !d.asked
	}
	return candidate, wake && !stopped, notified && !stopped
}

// forgetDelivered drops what the saved conversation was told already.
func (a *App) forgetDelivered() {
	for _, d := range a.due() {
		if slices.Contains(a.Session.DeliveredRuns, d.id) {
			d.forget()
		}
	}
}

// storeDeliveries saves what is due as soon as nothing else is running, and records the model call it owes. storing
// never waits for a draft, a shell pane or a tool reply that is itself held back; it reports false when the save
// failed.
func (a *App) storeDeliveries() bool {
	if a.historyWork != nil || !a.canAppend() {
		return true
	}
	a.forgetDelivered()
	candidate, wake, notified := a.undelivered()
	if len(candidate.DeliveredRuns) == len(a.Session.DeliveredRuns) {
		return true
	}
	if err := a.Store.Save(candidate); err != nil {
		a.notice = "what ended is not saved yet: " + err.Error()
		a.pause()
		return false
	}
	a.Session = candidate
	a.forgetDelivered()
	if wake && a.agentStopped {
		a.revive()
	}
	if wake {
		a.owe()
	}
	if notified {
		a.toolCalls, a.refused = 0, 0
	}
	return true
}

// deliver stores what is due, then starts the model call it owes once input is free. the owed call stays owed until
// it starts or its turn ends; a call that could not start is retried when the configuration changes or after a pause,
// never on every tick.
func (a *App) deliver() tea.Cmd {
	cmd := a.advanceHistory()
	if a.historyWork != nil {
		return cmd
	}
	if !a.owed() {
		a.receiptSession, a.receiptGeneration = "", ""
	}
	if a.paused() || !a.storeDeliveries() || a.receiptSession == "" || !a.canContinue() {
		return cmd
	}
	return tea.Batch(cmd, a.continueEvidence())
}
