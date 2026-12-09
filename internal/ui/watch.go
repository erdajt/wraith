package ui

import (
	"cmp"
	"fmt"
	"slices"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/vim"
)

// root is the conversation the user works in: the one on screen, or the one they left to look at an agent it
// started. agents belong to it, whichever of them is on screen.
func (a *App) root() *conversation {
	if a.home != nil {
		return a.home
	}
	return a.shown
}

// beside lists every live conversation that is not on screen: the user's own while they look at an agent, and
// the agents nobody is looking at.
func (a *App) beside() []*conversation {
	var all []*conversation
	if a.home != nil {
		all = append(all, a.home)
	}
	for _, c := range a.background {
		if c != a.shown {
			all = append(all, c)
		}
	}
	return all
}

// named says whose dialog or notice something is when it is not the conversation on screen's.
func (a *App) named(c *conversation) string {
	if c == a.home {
		return "your conversation"
	}
	return cmp.Or(c.label, c.Session.Title)
}

// show puts a conversation on screen. the user's own keeps working beside it, and so does every agent.
func (a *App) show(c *conversation) {
	if c == a.shown {
		return
	}
	root := a.root()
	a.home = root
	if c == root {
		a.home = nil
	}
	a.shown, a.conversation = c, c
	a.lent = nil
	a.resetChatNavigation()
	a.selected = max(0, len(c.Session.Messages)-1)
}

// watch puts an agent of the user's conversation on screen, working or at rest, so the user reads it as it
// writes and talks to it themselves. the user's own conversation answers to its id.
func (a *App) watch(name string) tea.Cmd {
	root := a.root()
	switch {
	case a.conversation != a.shown || a.editing:
		a.notice = "finish what is open first"
		return nil
	case name == "" || name == root.Session.ID:
		a.show(root)
		a.notice = "back in your conversation"
		return nil
	}
	id, err := a.agentNamed(name)
	if err != nil {
		a.notice = err.Error()
		return nil
	}
	c := a.background[id]
	if c == nil && a.shown.Session.ID == id {
		return nil
	}
	if c == nil {
		// an agent at rest is read from where it was saved; a prompt wakes it.
		saved, err := a.Store.LoadDirectory(id, a.Directory)
		if err != nil || saved.Parent != root.Session.ID {
			a.notice = "this conversation has no agent " + name
			return nil
		}
		c = &conversation{
			Session: saved, Client: root.Client, Info: root.Info,
			Variables: root.Variables, variableInventory: root.variableInventory,
			label: saved.Label, began: len(saved.Messages), agentStopped: true, ended: true,
		}
	}
	a.popup = nil
	a.show(c)
	a.notice = a.named(c) + " · " + a.standing(c) + " · what you send goes to it"
	return nil
}

// standing says in a word what a conversation is doing.
func (a *App) standing(c *conversation) string {
	switch {
	case c.ended || c.ending != "":
		return "at rest"
	case c.held != nil || c.popup != nil:
		return "asks you"
	}
	return "working"
}

// turnTo steps through the user's conversation and its agents in the order they were started, around the end.
func (a *App) turnTo(step int) tea.Cmd {
	root := a.root()
	stops := []string{root.Session.ID}
	for _, agent := range root.Session.Agents {
		stops = append(stops, agent.ID)
	}
	if len(stops) == 1 {
		a.notice = "this conversation has started no agents"
		return nil
	}
	at := max(0, slices.Index(stops, a.shown.Session.ID))
	return a.watch(stops[((at+step)%len(stops)+len(stops))%len(stops)])
}

// tell gives the agent on screen what the user typed. a working agent takes it with its next model call, as
// the user's own conversation does; one at rest is woken with it.
func (a *App) tell(text string) tea.Cmd {
	resting := a.shown
	if !resting.ended && resting.ending == "" {
		if len(a.queued) >= maxQueued {
			a.notice = fmt.Sprintf("%d prompts are already queued · draft retained", maxQueued)
			return nil
		}
		a.queued = append(a.queued, text)
		a.rememberInput(text)
		a.Prompt = vim.New()
		a.notice = "sent to " + a.named(resting)
		return a.sendQueued()
	}
	var woken *conversation
	var err error
	// what it answers the user reads here; the assistant that started it is not waiting for a report.
	cmd := a.within(a.home, func() tea.Cmd {
		var start tea.Cmd
		woken, start, err = a.startConversation(conversationSpec{Prompt: text, Resume: resting.Session.ID}, nil)
		return start
	})
	if err != nil {
		a.notice = err.Error() + " · draft retained"
		return nil
	}
	a.shown, a.conversation = woken, woken
	a.rememberInput(text)
	a.Prompt = vim.New()
	a.follow = true
	a.notice = "sent to " + a.named(woken)
	return cmd
}

// ownOnly refuses, while an agent is on screen, a command that changes a conversation or the model: there it
// would change the agent, or the user's conversation behind their back.
func (a *App) ownOnly(name string) bool {
	if a.home == nil {
		return true
	}
	switch name {
	case "help", "keymaps", "jobs", "history", "background", "pending", "blocks", "thinking", "theme", "context", "pins", "resume", "cancel", "mode", "export", "edit", "terminal-restart":
		return true
	}
	a.notice = "/" + name + " belongs to your own conversation · /resume or gT returns to it"
	return false
}

// turnKey reports which way a key steps through the conversations, if it is one of the two keys that do.
func (a *App) turnKey(key string) int {
	switch {
	case key == "":
	case key == a.Config.Keys["agent_next"]:
		return 1
	case key == a.Config.Keys["agent_previous"]:
		return -1
	}
	return 0
}

// place names the agent on screen and where it stands among the conversations, for the top of the screen.
func (a *App) place() string {
	if a.home == nil {
		return ""
	}
	agents := a.home.Session.Agents
	at := slices.IndexFunc(agents, func(agent session.Agent) bool { return agent.ID == a.shown.Session.ID })
	return fmt.Sprintf("agent %d/%d · %s · %s", at+1, len(agents), a.named(a.shown), a.standing(a.shown))
}

// started reports whether a name is that of an agent the user's conversation started and still knows.
func (a *App) started(name string) bool {
	id, err := a.agentNamed(name)
	if err != nil {
		return false
	}
	if c := a.background[id]; c != nil {
		return c.Session.Parent == a.root().Session.ID
	}
	return slices.ContainsFunc(a.root().Session.Agents, func(agent session.Agent) bool { return agent.ID == id })
}
