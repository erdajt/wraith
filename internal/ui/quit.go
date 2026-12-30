package ui

import (
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/erdajt/wraith/internal/session"
)

type closeRequest struct {
	All, Force, Save bool
	Window           uint64
}

// quit requests an application exit while retaining unsent input until the user decides.
func (a *App) quit() tea.Cmd { return a.closeWorkspace(closeRequest{All: true}) }

// closeWorkspace saves a consistent session before closing a view or shutting down. a queued prompt is unsent input
// and is treated as the draft it came from. the windows share one prompt and one conversation, so closing one of
// several asks and saves nothing, unless it discards the draft. quitting again while the first is under way saves
// nothing more.
func (a *App) closeWorkspace(request closeRequest) tea.Cmd {
	select {
	case <-a.done:
		return tea.Quit
	default:
	}

	exiting := request.All || len(a.windows) == 1
	if !exiting && !request.Force {
		a.closeWindow(request.Window)
		return nil
	}
	if exiting && a.historyWork != nil && a.historyWork.phase == nil {
		a.notice = historyUnresolved
		return nil
	}
	if exiting && a.historyWork != nil && a.historyWork.undo != nil && a.historyWork.undo.committed() {
		a.notice = "files are being restored · quit again once they are back"
		return nil
	}
	if exiting && a.home != nil && a.onScreen() && !request.All {
		return a.watch("")
	}
	if exiting {
		for _, c := range a.conversations() {
			c.queueSaid()
		}
		children := a.beside()
		if a.home != nil {
			children = append(children, a.shown)
		}
		if claim := a.claimedPrompt(); claim != nil && !slices.Contains(children, claim.owner) {
			children = append(children, claim.owner)
		}
		root := a.root()
		children = slices.DeleteFunc(children, func(c *conversation) bool { return c == root })
		slices.SortFunc(children, func(a, b *conversation) int { return strings.Compare(a.Session.ID, b.Session.ID) })
		children = slices.DeleteFunc(children, func(c *conversation) bool {
			claim := a.claimedPrompt()
			return len(c.queued) == 0 && (claim == nil || claim.owner != c)
		})
		if len(children) > 0 && !request.Save && !request.Force {
			a.notice = "unsent draft for " + a.named(children[0]) + " · :wq saves and quits · :qa! quits and discards"
			return nil
		}

		var held []*conversation
		for _, c := range a.conversations() {
			a.within(c, func() tea.Cmd { a.cancelAdmission(); return nil })
			if len(c.queued) > 0 && !c.queuedDraft {
				c.queuedDraft = true
				held = append(held, c)
			}
		}
		for _, c := range children {
			if err := a.saveConversationDraft(c, true, request.Force); err != nil {
				for _, waiting := range held {
					waiting.queuedDraft = false
				}
				a.notice = "save failed; session remains open: " + err.Error()
				return nil
			}
		}
	}

	if exiting {
		if a.home != nil && a.onScreen() {
			a.show(a.home)
		}
		a.restoreQueued()
	}
	if a.Prompt.String() != "" && !request.Force && !request.Save {
		a.notice = "unsent draft · :w sends · :wq saves and quits · :qa! quits and discards"
		return nil
	}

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
		candidate.Add(partial)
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
		a.closeWindow(request.Window)
		return nil
	}
	for _, c := range a.background {
		a.within(c, a.keepPartial)
	}
	a.Close()
	return tea.Quit
}

// closeWindow closes one of several windows: the one given, or the one in use.
func (a *App) closeWindow(id uint64) {
	if id != 0 {
		a.focusWindow(id)
	}
	a.windowAction("c")
}
