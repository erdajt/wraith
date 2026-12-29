package ui

import (
	"cmp"
	"slices"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/judge"
	"github.com/erdajt/wraith/internal/session"
)

// inputLive reports whether the user is in the middle of input that a dialog opening now would capture.
// a draft, a command line, a selection, a key sequence, an open menu, a shell pane and a plugin surface all count,
// and so does any key pressed within the last second. it is about the user, so it reads the conversation on screen.
func (a *App) inputLive() bool {
	return a.inputOpen() || a.focusedSurfaceView() != nil || a.loading || a.Prompt.String() != "" || time.Since(a.lastKey) < time.Second
}

// inputOpen reports whether something of the host's besides the draft would receive the user's next key.
func (a *App) inputOpen() bool {
	if a.mouseSelection != nil || a.mousePress != nil && !a.mousePress.canceled {
		return true
	}
	if a.shown.inspection != nil || a.shown.popup != nil || a.lent != nil || a.pluginDialog != nil || a.editing {
		return true
	}
	if a.commandMode || a.searchMode || a.visualMode != "" || len(a.keyPending) > 0 {
		return true
	}
	return a.chatCount != "" || a.chatG || a.chatZ || a.chatMotionPending != ""
}

// raise opens a question the assistant caused, or holds it while the user's input is live or it is off screen,
// where nobody could answer it. open runs before any dialog exists, so no key meant for something else answers it.
// a conversation holds one question at a time: its loop makes no model call while one waits, so no second arises.
func (a *App) raise(q *question) tea.Cmd {
	q.row = ""
	if a.historyWork != nil || !a.onScreen() || a.inputLive() {
		a.held = q
		return nil
	}
	a.held, a.wary = nil, false
	return q.open()
}

// propose puts a request the assistant made before the user. outside blocks mode it is raised as a question.
// in blocks mode nothing opens by itself: the request waits as a row at the end of the conversation, which says
// what it is, until the user opens it there or with /pending.
func (a *App) propose(q *question) tea.Cmd {
	if a.protocol() != "blocks" {
		return a.raise(q)
	}
	return a.wait(q)
}

// wait leaves a question as a row of the conversation until the user opens it.
func (a *App) wait(q *question) tea.Cmd {
	a.held = q
	a.notice = "the " + q.label + " waits · enter on its row or /pending decides"
	return nil
}

// quiet reports a request that waits as a row of the conversation and opens only when the user asks.
func (c *conversation) quiet() bool {
	return c.held != nil && c.held.row != ""
}

// deciding reports whether a command request has its dialog or is about to get it.
// a request held for later is not a dialog: until it opens, every command and key stays the user's.
func (a *App) deciding() bool {
	return a.proposal != nil && a.held == nil
}

// openHeld opens the held question of the conversation on screen once input is free, or at once when the user asks.
// an approval nobody asked to see opens on a choice that runs nothing, in case a key was already on its way.
func (a *App) openHeld(asked bool) tea.Cmd {
	if a.historyWork != nil && (!asked || a.historyWork.intent == nil) {
		return nil
	}
	if a.inspection != nil || a.held == nil || !a.onScreen() || a.busy || a.loading || a.editing || a.popup != nil || a.pluginDialog != nil {
		return nil
	}
	if !asked && (a.admission != nil || a.inputLive() || a.quiet()) {
		return nil
	}
	open := a.held.open
	a.held, a.wary = nil, !asked
	return open()
}

// openRow opens the request that waits as a row because the user asked for it there, and says why when it
// cannot open yet.
func (a *App) openRow() tea.Cmd {
	label := a.waiting()
	cmd := a.openHeld(true)
	if a.held != nil {
		a.notice = "the " + label + " opens after the current dialog or operation"
	}
	return cmd
}

// lend draws the longest waiting background dialog over the screen; its keys act on the conversation that asked.
func (a *App) lend(asked bool) tea.Cmd {
	if a.historyWork != nil || a.shown.inspection != nil || a.lent != nil || a.shown.popup != nil || a.pluginDialog != nil || a.editing || !asked && a.inputLive() {
		return nil
	}
	var next *conversation
	for _, c := range a.beside() {
		if c.held == nil && c.popup == nil || !asked && c.popup == nil && c.quiet() {
			continue
		}
		if next == nil || c.Session.Created.Before(next.Session.Created) || c.Session.Created.Equal(next.Session.Created) && c.Session.ID < next.Session.ID {
			next = c
		}
	}
	if next == nil {
		return nil
	}
	a.lent = next
	cmd := a.within(next, func() tea.Cmd {
		if a.held == nil {
			return nil
		}
		open := a.held.open
		a.held, a.wary = nil, !asked
		return open()
	})
	a.unlend()
	return cmd
}

// unlend gives the screen back once the lent conversation has no dialog left.
func (a *App) unlend() {
	if a.lent != nil && (a.lent.popup == nil || a.lent.ended) {
		a.lent = nil
	}
}

// unresolved says how the user settles work on file history that waits for them, and is empty when none does. no
// request goes on before that.
func (a *App) unresolved() string {
	switch work := a.historyWork; {
	case work == nil || work.phase != nil:
		return ""
	case work.command != nil || work.file != nil:
		return historyUnsaved
	}
	return historyUnresolved
}

// blocked names the call of a conversation that waits for file history to be settled.
func (a *App) blocked(c *conversation) string {
	if call := c.taken(); call != nil && a.unresolved() != "" {
		return cmp.Or(a.toolOf(call.Name).label, "call to "+call.Name)
	}
	return ""
}

// waiting names the first question or request that waits for the user, on screen or beside it.
func (a *App) waiting() string {
	if a.shown.held != nil {
		return a.shown.held.label
	}
	if call := a.blocked(a.shown); call != "" {
		return call
	}
	label := ""
	for _, c := range a.beside() {
		asks := "request"
		if c.held != nil {
			asks = c.held.label
		} else if call := a.blocked(c); call != "" {
			asks = call
		} else if c.popup == nil || c == a.lent {
			continue
		}
		if name := a.named(c) + " · " + asks; label == "" || name < label {
			label = name
		}
	}
	return label
}

// dropHeld forgets a held question together with the work it belonged to.
func (a *App) dropHeld() {
	a.held = nil
}

// approveProposal opens the approval of the pending request, if it still exists.
// one that could not be shown could never be answered: it is dropped, and the conversation is told why.
func (a *App) approveProposal() tea.Cmd {
	request := a.proposal
	if request == nil {
		return nil
	}
	request.revising = false
	if a.dangerous && request.Continue {
		return a.runUnasked()
	}
	cmd := a.approve(*request)
	if a.proposal != request {
		return cmd
	}
	if !request.Continue {
		a.proposal = nil
		return cmd
	}
	why := a.Variables.Redact(a.notice)
	return tea.Batch(cmd, a.notRun(request, "was not offered to the user and did not run", why))
}

// cautious moves an approval nobody asked to see onto a choice that runs nothing.
func (a *App) cautious() {
	if a.wary && a.popup != nil {
		a.popup.Index = max(0, slices.IndexFunc(a.popup.Items, func(i item) bool { return i.Value == cmp.Or(a.popup.Asks.safe, "view") }))
	}
	a.wary = false
}

// reoffer gives a request that has lost its dialog the dialog back and keeps the status line that says why.
// a request is decided by the user or told to the model; it is never left pending with nothing on screen.
func (a *App) reoffer() tea.Cmd {
	if a.proposal == nil || a.held != nil || a.popup.asks("command") || a.busy || a.editing {
		return nil
	}
	why := a.notice
	cmd := a.offer()
	if a.proposal != nil {
		a.notice = why
	}
	return cmd
}

// offer puts the assistant's pending request to whoever decides in the current mode.
// in dangerous mode that is nobody, so there is no dialog to keep away from the user's keys.
// auto mode runs a plainly read-only command without the model call a check costs, and checks a request once.
func (a *App) offer() tea.Cmd {
	request := a.proposal
	if request == nil {
		return nil
	}
	label, row := "command approval", session.Brief(request.Title, "", request.Command)
	if request.Extension != nil {
		label, row = "tool approval", request.Command
	}
	if a.historyWork != nil {
		return a.raise(a.commandQuestion(label, "", func() tea.Cmd {
			if a.proposal != request {
				return nil
			}
			return a.offer()
		}))
	}
	if a.editedBefore(request) {
		return a.runEdited(request)
	}
	if request.Continue {
		switch {
		case a.dangerous:
			return a.approveProposal()
		case a.mode() == "auto" && !request.judged && request.Extension == nil && judge.ReadOnly(request.Command):
			request.judged = true
			return a.runUnasked()
		case a.mode() == "auto" && !request.judged && request.Extension == nil:
			return a.startJudge(judge.Action{Command: a.Variables.Redact(request.Command), Background: request.Background || request.Notify}, request)
		case a.mode() == "auto" && !request.judged:
			return a.startJudge(judge.Action{Tool: request.Command, Arguments: a.Variables.Redact(string(request.Extension.asked))}, request)
		}
	}
	if request.Notify {
		row += " · notifies when finished"
	}
	return a.propose(a.commandQuestion(label, a.Variables.Redact(row), a.approveProposal))
}

// mode is the execution mode in force: the saved one, or dangerous while that is switched on.
func (a *App) mode() string {
	if a.dangerous {
		return "dangerous"
	}
	return a.Config.Execution.Mode
}

// protocol is how the assistant takes part under the mode in force; dangerous mode always drives the steps.
func (a *App) protocol() string {
	if a.dangerous {
		return "agent"
	}
	return a.Config.Execution.Protocol()
}

// modeCommand shows or sets the execution mode. a saved mode is written to configuration; dangerous is not.
// a mode that changes how requests are made waits for the reply being written; who approves changes at once.
func (a *App) modeCommand(arg string) tea.Cmd {
	var cmd tea.Cmd
	switch arg {
	case "":
	case "manual", "blocks", "auto":
		if a.replying() && (arg == "blocks") != (a.protocol() == "blocks") {
			return a.later("mode", "mode "+arg, false, func() tea.Cmd { return a.modeCommand(arg) })
		}
		a.dangerous = false
		if a.Config.Execution.Mode != arg {
			cmd = a.change("execution.mode", arg)
			if a.Config.Execution.Mode != arg {
				return cmd
			}
		}
	case "dangerous":
		if a.demo {
			a.notice = "dangerous mode is disabled in demo mode"
			return nil
		}
		if a.replying() && a.protocol() == "blocks" {
			return a.later("mode", "mode dangerous", false, func() tea.Cmd { return a.modeCommand(arg) })
		}
		a.dangerous = true
	default:
		a.notice = "usage: /mode blocks, manual, auto or dangerous"
		return nil
	}
	a.notice = map[string]string{
		"blocks":    "mode: blocks · the assistant suggests and requests commands; you approve each and decide what it sees",
		"manual":    "mode: manual · the assistant works through the task; you approve each command and tool call",
		"auto":      "mode: auto · a separate check lets requests that stay inside your task run without asking; the rest come to you",
		"dangerous": "mode: dangerous · the assistant's commands and tool calls run without asking, until you quit or change the mode",
	}[a.mode()]
	return cmd
}
