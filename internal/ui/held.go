package ui

import (
	"slices"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/judge"
)

// inputLive reports whether the user is in the middle of input that a dialog opening now would capture.
// a draft, a command line, a selection, a key sequence, an open menu, a shell pane and a plugin surface all count,
// and so does any key pressed within the last second. it is about the user, so it reads the conversation on screen.
func (a *App) inputLive() bool {
	if a.shown.popup != nil || a.lent != nil || a.pluginDialog != nil || a.editing || a.loading {
		return true
	}
	if a.Prompt.String() != "" || a.commandMode || a.searchMode || a.visualMode != "" || len(a.keyPending) > 0 {
		return true
	}
	if a.chatCount != "" || a.chatG || a.chatZ || a.chatMotionPending != "" {
		return true
	}
	if strings.HasPrefix(a.focus, "terminal") || a.focusedSurfaceView() != nil {
		return true
	}
	return time.Since(a.lastKey) < time.Second
}

// raise opens a question the assistant caused, or holds it while the user's input is live.
// open runs before any dialog of the question exists, so nothing of it can be answered by a key meant for something else.
// a conversation holds one question at a time: its loop makes no model call while one waits, so no second can arise.
// a conversation that is not on screen always holds, because its question can only be answered where the user can see it.
func (a *App) raise(label string, open func() tea.Cmd) tea.Cmd {
	if !a.onScreen() || a.inputLive() {
		a.held = &question{label, open}
		return nil
	}
	a.held, a.wary = nil, false
	return open()
}

// deciding reports whether a command request has its dialog or is about to get it.
// a request held for later is not a dialog: until it opens, every command and key stays the user's.
func (a *App) deciding() bool {
	return a.proposal != nil && a.held == nil
}

// openHeld opens the held question of the conversation on screen once input is free, or at once when the user asks.
func (a *App) openHeld(asked bool) tea.Cmd {
	if a.held == nil || !a.onScreen() || a.busy || a.loading || a.editing || a.popup != nil || a.pluginDialog != nil {
		return nil
	}
	if !asked && a.inputLive() {
		return nil
	}
	open := a.held.open
	// an approval nobody asked to see opens on a choice that runs nothing, in case a key was already on its way.
	a.held, a.wary = nil, !asked
	return open()
}

// lend draws the longest waiting background dialog over the screen; its keys act on the conversation that asked.
func (a *App) lend(asked bool) tea.Cmd {
	if a.lent != nil || a.shown.popup != nil || a.pluginDialog != nil || a.editing || !asked && a.inputLive() {
		return nil
	}
	var next *conversation
	for _, c := range a.background {
		if c.held == nil && c.popup == nil {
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

// waiting names the first question that waits for the user, on screen or beside it.
func (a *App) waiting() string {
	if a.shown.held != nil {
		return a.shown.held.label
	}
	label := ""
	for _, c := range a.background {
		asks := "request"
		if c.held != nil {
			asks = c.held.label
		} else if c.popup == nil || c == a.lent {
			continue
		}
		if name := strings.TrimPrefix(c.label+" · "+asks, " · "); label == "" || name < label {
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
func (a *App) approveProposal() tea.Cmd {
	request := a.proposal
	if request == nil {
		return nil
	}
	// a change request that was given up leaves the request as it was.
	request.revising = false
	if a.dangerous && request.Continue {
		// nobody is asked.
		return a.runUnasked()
	}
	cmd := a.approve(*request)
	if a.proposal == request {
		// it could not be shown, so it could never be answered; the status line says why, and so does the conversation.
		a.proposal = nil
		if request.Continue {
			a.unanswered("the request was not offered to the user and did not run: "+a.Variables.Redact(a.notice)+".", a.notice)
		}
	}
	return cmd
}

// cautious moves an approval nobody asked to see onto its viewing choice.
func (a *App) cautious() {
	if a.wary && a.popup != nil {
		a.popup.Index = max(0, slices.IndexFunc(a.popup.Items, func(i item) bool { return i.Value == "view" }))
	}
	a.wary = false
}

// reoffer gives a request that has lost its dialog the dialog back and keeps the status line that says why.
// a request is decided by the user or told to the model; it is never left pending with nothing on screen.
func (a *App) reoffer() tea.Cmd {
	if a.proposal == nil || a.held != nil || a.popup != nil || a.busy || a.editing {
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
func (a *App) offer() tea.Cmd {
	if p := a.proposal; p != nil && p.Continue {
		switch {
		case a.dangerous:
			return a.approveProposal()
		case a.mode() == "auto" && !p.judged && p.Extension == nil && judge.ReadOnly(p.Command):
			// a command that plainly only reads is what the check's own rules clear, so it runs without the
			// seconds a model call takes.
			p.judged = true
			return a.runUnasked()
		case a.mode() == "auto" && !p.judged && p.Extension == nil:
			// a request is checked once: one the check sent to the user stays the user's to decide.
			return a.startJudge(judge.Action{Command: a.Variables.Redact(p.Command), Background: p.Background}, p, nil)
		}
	}
	return a.raise("command approval", a.approveProposal)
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
func (a *App) modeCommand(arg string) tea.Cmd {
	var cmd tea.Cmd
	switch arg {
	case "":
	case "manual", "blocks", "auto":
		// a mode that changes how the assistant makes requests waits for the reply being written under the
		// old one; a change of who approves takes effect at once.
		if a.replying() && (arg == "blocks") != (a.protocol() == "blocks") {
			return a.later("mode", "mode "+arg, false, func() tea.Cmd { return a.modeCommand(arg) })
		}
		a.dangerous = false
		if a.Config.Execution.Mode != arg {
			cmd = a.change("execution.mode", arg)
			if a.Config.Execution.Mode != arg {
				// the status line already says why the mode could not be saved.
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
