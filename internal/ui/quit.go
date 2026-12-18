package ui

import (
	tea "github.com/charmbracelet/bubbletea"

	"github.com/erdajt/wraith/internal/session"
)

type closeRequest struct {
	All, Force, Save bool
	Window           uint64
}

// quit requests an application exit while retaining unsent input until the user decides.
func (a *App) quit() tea.Cmd { return a.closeWorkspace(closeRequest{All: true}) }

// closeWorkspace saves a consistent session before closing a view or shutting down.
// closing an agent's conversation leads back to the user's own, where quitting is decided.
// a queued prompt is unsent input, so leaving treats it as the draft it came from.
func (a *App) closeWorkspace(request closeRequest) tea.Cmd {
	if a.home != nil && a.onScreen() {
		if !request.All {
			return a.watch("")
		}
		a.show(a.home)
	}
	if request.All || len(a.windows) == 1 {
		a.restoreQueued()
	}
	if a.Prompt.String() != "" && !request.Force && !request.Save {
		a.notice = "unsent draft · :w sends · :wq saves and quits · :q! closes and discards · :qa! quits and discards"
		return nil
	}

	exiting := request.All || len(a.windows) == 1
	if exiting {
		for _, c := range a.conversations() {
			if c.decision == nil {
				continue
			}
			if c.busy {
				a.notice = "response is stopping · quit again when it stops"
				return nil
			}
			saved := false
			a.within(c, func() tea.Cmd { saved = a.saveDecision(); return nil })
			if !saved {
				a.notice = c.notice + " · session remains open"
				return nil
			}
		}
	}
	candidate := a.Session.Clone()
	candidate.Draft = ""
	if request.Save {
		candidate.Draft = a.Prompt.String()
	}
	if exiting && a.busy && !a.compacting && (a.partial.Content != "" || a.partial.Thinking != "") {
		partial := a.partial
		partial.Interrupted = true
		candidate.Messages = append(candidate.Messages, partial)
	}
	if !a.demo {
		keep := a.Store.Save
		if exiting && candidate.Empty() {
			keep = func(s session.Session) error { return a.Store.Forget(s.ID) }
		}
		if err := keep(candidate); err != nil {
			a.notice = "save failed; session remains open: " + err.Error()
			return nil
		}
	}
	a.Session = candidate
	if request.Force {
		a.Prompt.Set("")
	}
	if !exiting {
		if request.Window != 0 {
			a.focusWindow(request.Window)
		}
		a.windowAction("c")
		return nil
	}
	for _, c := range a.background {
		a.within(c, a.keepPartial)
	}
	a.Close()
	return tea.Quit
}
