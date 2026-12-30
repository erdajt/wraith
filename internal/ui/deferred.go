package ui

import (
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

// deferredChange is something the user asked for while the assistant was answering and that has to wait for it:
// a change to what the model is or reads, or a command that replaces the conversation being answered.
// rest waits until nothing of the conversation runs, turn also for the requests its turn still sends by itself; free
// also waits for an open request and any dialog.
type deferredChange struct {
	key, said string
	rest      bool
	turn      bool
	free      bool
	replace   bool
	apply     func() tea.Cmd
}

// uiSettings are the settings that only change how wraith looks and is driven. every other setting changes what
// the model is or is sent, and so waits for a reply that is being written.
var uiSettings = []string{"packages", "theme", "themes", "appearance", "animations", "tips", "escape_cancels", "titles", "keys", "keymaps", "key_timeout", "leader", "bindings", "clipboard", "editor", "terminal", "shell"}

// later makes a change to what the model is or reads. while the assistant answers, the change is taken and waits:
// the request in flight was made under the old state, and the next one is made under the new. with rest the
// change waits until nothing of the conversation runs. said names the change in the status line.
func (a *App) later(key, said string, rest bool, apply func() tea.Cmd) tea.Cmd {
	if !a.answering() {
		return apply()
	}
	a.takeLater(deferredChange{key: key, said: said, rest: rest, apply: apply})
	return nil
}

// replacesPackages replaces them when the assistant neither answers nor is about to be asked again.
func (a *App) replacesPackages(said string, apply func() tea.Cmd) tea.Cmd {
	if !a.answering() && !a.goesOn() {
		return apply()
	}
	a.takeLater(deferredChange{key: "reload", said: said, rest: true, turn: true, apply: apply})
	return nil
}

// takeLater keeps a change until its wait is over, in place of one of the same key.
func (a *App) takeLater(change deferredChange) {
	a.deferred = slices.DeleteFunc(a.deferred, func(d deferredChange) bool { return d.key == change.key })
	a.deferred = append(a.deferred, change)
	a.notice = change.said + " · applies when this response is finished"
}

// answering reports whether the conversation on screen prepares a prompt or is being answered.
func (a *App) answering() bool {
	return a.onScreen() && (a.busy || a.admission != nil && !a.admission.failed)
}

// goesOn reports whether the turn is about to send its next request by itself.
func (a *App) goesOn() bool {
	return a.owed() && !a.paused() && a.canContinue() && a.withheld() == ""
}

// afterStop runs a command that replaces the conversation being answered. the answer is stopped first, the
// way /cancel stops it, and the command runs as soon as the stop has taken effect.
// a queued prompt is the user's unsent words, so they decide what becomes of it before the chat is replaced.
func (a *App) afterStop(key, said string, run func() tea.Cmd) tea.Cmd {
	if a.promptWaits() {
		return nil
	}
	if !a.onScreen() || !a.busy {
		return run()
	}
	a.interrupt()
	if a.cancel != nil {
		a.cancel()
	}
	a.discardEditor()
	draft := a.Prompt.String()
	a.deferred = slices.DeleteFunc(a.deferred, func(d deferredChange) bool { return d.key == key })
	a.deferred = append(a.deferred, deferredChange{key: key, said: said, rest: true, replace: true, apply: func() tea.Cmd {
		if !a.onScreen() {
			a.notice = said + " cancelled · return to this conversation to try again"
			return nil
		}
		if current := a.Prompt.String(); len(a.queued) > 0 || current != "" && current != draft {
			a.notice = said + " cancelled · new input kept"
			return nil
		}
		return run()
	}})
	a.notice = "stopping the response · then " + said
	return nil
}

// afterTurn takes something of the user's that needs the terminal or the approval of the conversation, and does it
// once the turn on screen has left both free. it may be asked for in one conversation and wait on another's reply.
func (a *App) afterTurn(key, said string, apply func() tea.Cmd) tea.Cmd {
	owner, waits := a.conversation, a.shown
	if !waits.busy && waits.admission == nil {
		waits = owner
	}
	if key == "editor" && slices.ContainsFunc(waits.deferred, func(d deferredChange) bool { return d.replace }) {
		a.notice = "the conversation is being replaced · open the editor afterward"
		return nil
	}
	waits.deferred = slices.DeleteFunc(waits.deferred, func(d deferredChange) bool { return d.key == key })
	waits.deferred = append(waits.deferred, deferredChange{key: key, said: said, rest: true, free: true, apply: func() tea.Cmd { return a.within(owner, apply) }})
	a.notice = said + " · opens when this response is finished"
	return nil
}

// discardEditor sets aside queued editing when its conversation is replaced.
func (a *App) discardEditor() {
	a.deferred = slices.DeleteFunc(a.deferred, func(d deferredChange) bool { return d.key == "editor" })
}

// settleDeferred makes every change whose wait is over; it runs after each step of the workspace.
func (a *App) settleDeferred() tea.Cmd { return a.applyDeferred(true) }

// applyDeferred makes the changes whose wait is over, in the order they were asked for. a finished reply
// applies only the changes to what the model is sent, before it takes up what the reply asks for; the ones
// that wait for the conversation itself follow once that is taken up, so they cannot run ahead of it.
func (a *App) applyDeferred(rest bool) tea.Cmd {
	if a.historyWork != nil || len(a.deferred) == 0 {
		return nil
	}
	waiting := a.deferred
	a.deferred = nil
	var cmds []tea.Cmd
	var kept []deferredChange
	for _, change := range waiting {
		taken := a.shown.inspection != nil || a.held != nil || a.taken() != nil || a.popup != nil
		if a.historyWork != nil || a.admission != nil && !a.admission.failed || change.rest && (!rest || a.busy) || change.turn && a.goesOn() || !change.rest && a.busy || change.free && taken {
			kept = append(kept, change)
			continue
		}
		cmds = append(cmds, change.apply())
	}
	a.deferred = append(kept, a.deferred...)
	return tea.Batch(cmds...)
}

// resumeAfterLoad lets a turn go on that waited for a model changed in the middle of it. a turn that was
// stopped or replaced while the model loaded stays as it is.
func (a *App) resumeAfterLoad(loaded bool) tea.Cmd {
	var cmds []tea.Cmd
	for _, c := range a.conversations() {
		cmds = append(cmds, a.within(c, func() tea.Cmd {
			wait := a.modelWait
			a.modelWait = ""
			if wait == "" || wait != a.Session.ID+"/"+a.generation || a.agentStopped || a.busy {
				return nil
			}
			if !loaded {
				a.notice += " · /retry continues once a model is available"
				return nil
			}
			return a.startChat()
		}))
	}
	return tea.Batch(cmds...)
}

// modelSetting reports whether a setting changes what the model is or is sent.
func modelSetting(key string) bool {
	top, _, _ := strings.Cut(key, ".")
	return !slices.Contains(uiSettings, top)
}

// queueSaid makes a queued prompt of what the user said instead of deciding, while the answer cannot be acted on yet.
func (c *conversation) queueSaid() {
	if call := c.taken(); call != nil && call.gating.answer != nil && call.gating.answer.Prompt != "" {
		c.queued = append(c.queued, call.gating.answer.Prompt)
		call.gating.answer.Prompt = ""
	}
}

// promptWaits reports whether the user has words that are not in the conversation yet, and tells them how to get at
// those.
func (a *App) promptWaits() bool {
	a.queueSaid()
	if len(a.queued) == 0 {
		return false
	}
	a.notice = "a queued prompt is waiting · press " + a.Config.Keys["cancel"] + " to edit it"
	return true
}
