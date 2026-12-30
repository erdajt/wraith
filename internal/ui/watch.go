package ui

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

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

// show puts a conversation on screen. the user's own keeps working beside it, and so does every agent. private values
// that changed while it was beside the screen are asked for now.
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
	c.provided.due = c.provided.due || c.provided.stale && c.provided.asking == nil
	if a.queuedDraft {
		a.restoreQueued()
	}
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
		if a.queuedDraft {
			a.restoreQueued()
		}
		return nil
	}
	id, err := a.agentNamed(name)
	if err != nil {
		a.notice = err.Error()
		return nil
	}
	c := a.background[id]
	if c == nil && a.shown.Session.ID == id {
		c = a.shown
	}
	if claim := a.claimedPrompt(); c == nil && claim != nil && claim.owner.Session.ID == id && claim.owner.Session.Parent == root.Session.ID {
		c = claim.owner
	}
	if c == nil {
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
	if a.queuedDraft {
		a.restoreQueued()
	}
	a.recoverPrompt()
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
// direct has a working agent told that the user now writes to it; a woken one reports to nobody but the user.
func (a *App) tell(text string) tea.Cmd {
	if !a.busy && !a.saveDecision() {
		return nil
	}
	resting := a.shown
	if !resting.ended && resting.ending == "" {
		if len(a.queued) >= maxQueued {
			a.notice = fmt.Sprintf("%d prompts are already queued · draft retained", maxQueued)
			return nil
		}
		a.direct = true
		a.queued = append(a.queued, text)
		if saved := a.queuedPromptClaim(); saved != nil {
			a.queuedSaved = saved
		}
		a.rememberInput(text)
		a.Prompt = vim.New()
		a.promptClaim = nil
		a.notice = "sent to " + a.named(resting)
		if a.admission != nil {
			a.admission.failed = false
			return a.advancePrompt()
		}
		return a.sendQueued()
	}
	var woken *conversation
	var err error
	saved := a.queuedPromptClaim()
	cmd := a.within(a.home, func() tea.Cmd {
		var start tea.Cmd
		woken, start, err = a.startConversation(conversationSpec{Prompt: text, Resume: resting.Session.ID, Notice: userSpeaks, savedDraft: saved}, nil)
		return start
	})
	if err != nil {
		a.notice = err.Error() + " · draft retained"
		return nil
	}
	a.shown, a.conversation = woken, woken
	a.rememberInput(text)
	a.Prompt = vim.New()
	a.promptClaim = nil
	a.follow = true
	a.notice = "sent to " + a.named(woken)
	return cmd
}

// ownOnly refuses, while an agent is on screen, a command that changes a conversation or the provider: there it
// would change the agent, or the user's conversation behind their back. /model is the agent's own there, and so is
// /retry for a prompt of the agent that could not be sent.
func (a *App) ownOnly(name string) bool {
	beside := slices.ContainsFunc(commandSpecs, func(spec commandSpec) bool { return spec.Name == name && spec.Anywhere })
	if beside || name == "retry" && a.admission != nil && a.admission.failed {
		return true
	}
	return a.atHome(name)
}

// atHome refuses a command of the user's own conversation while an agent is on screen.
func (a *App) atHome(name string) bool {
	if a.home != nil {
		a.notice = "/" + name + " belongs to your own conversation · /resume or gT returns to it"
	}
	return a.home == nil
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

// userSpeaks tells an agent that the user has opened its conversation and writes to it themselves.
const userSpeaks = "the user has opened this conversation and is reading it. from here on a message may be written by the user themselves: answer them directly, and still end with a report when you were given a task."

// stopNamed stops an agent of the user's conversation by name, working or asking; one at rest has nothing to stop.
func (a *App) stopNamed(name string) {
	id, err := a.agentNamed(name)
	if err != nil {
		a.notice = err.Error()
		return
	}
	c := a.background[id]
	if c == nil || c.ended || c.Session.Parent != a.root().Session.ID {
		a.notice = "that agent is at rest"
		return
	}
	a.stopConversation(c, "stopped by the user")
	a.notice = "stopping " + a.named(c)
}

// closePages closes the floating pages extensions opened but one, so a shell that opens, floating or beside the
// conversation, has nothing over it and has the keys.
func (a *App) closePages(keep string) {
	for handle, id := range a.surfaceWindows {
		if view := a.windows[id]; handle != keep && view != nil && view.surface != nil && view.surface.window.Kind == "float" {
			if err := a.closeSurfaceWindow(handle); err != nil {
				a.notice = err.Error()
			}
		}
	}
}

// modeName is the editing mode as the top row names it.
func (a *App) modeName() string {
	if a.focus != "chat" {
		return a.Prompt.Status()
	}
	if _, shell := a.shell(); shell != nil {
		return "TERMINAL"
	}
	if view := a.focusedSurfaceView(); view != nil {
		return view.reader.Buffer.Status()
	}
	if a.visualMode != "" {
		return strings.ToUpper(a.visualMode)
	}
	return "NORMAL " + a.chatCount
}

// statusSnapshot is what an extension that draws a status line or a page of agents reads: where the user is,
// what the model is and has used, and what every agent of the user's conversation is doing.
// only the newest 64 agents are listed, so a long history is not sent with every callback.
func (a *App) statusSnapshot() map[string]any {
	root := a.root()
	mode := a.modeName()
	execution := a.Config.Execution.Mode
	if a.dangerous {
		execution = "dangerous"
	}
	agents := []map[string]any{}
	working, asking := 0, 0
	listed := root.Session.Agents
	listed = listed[max(0, len(listed)-64):]
	for _, agent := range listed {
		entry := map[string]any{"id": agent.ID, "name": agent.Name, "state": "at rest", "on_screen": a.shown.Session.ID == agent.ID}
		if c := a.background[agent.ID]; c != nil && !c.ended {
			state := a.standing(c)
			entry["state"], entry["job"], entry["messages"] = state, c.job, len(c.Session.Messages)
			entry["phase"], entry["busy"] = c.phase, c.busy
			switch state {
			case "working":
				working++
			case "asks you":
				asking++
			}
		}
		agents = append(agents, entry)
	}
	on := ""
	if a.home != nil {
		on = a.named(a.shown)
	}
	jobs := a.commandActivity(a.shown)
	activity := a.shown.activity(jobs)
	p := a.Config.Palette()
	background := "theme"
	if p.BG == "" {
		background = "inherit"
	}
	return map[string]any{
		"palette":          map[string]any{"bg": p.Ink, "fg": p.FG, "muted": p.Muted, "accent": p.Accent, "second": p.Second, "border": p.Border, "warn": p.Warn, "variable": p.Variable},
		"background":       background,
		"working":          activity.active,
		"latest_user":      a.latestUserStatus(),
		"activity":         activity.text(a.shown),
		"commands_running": jobs.running, "commands_waited": jobs.waited,
		"mode": mode, "focus": a.focus, "provider": a.Config.Provider, "model": a.Session.Model,
		"thinking": a.Config.Thinking, "execution_mode": execution, "connected": a.connected,
		"tokens": a.chatUsed(), "context": a.contextLimit(), "busy": a.busy, "phase": a.phase, "queued": len(a.queued),
		"provider_kind": a.Config.Providers[a.Config.Provider].Kind, "width": a.width, "tips": a.Config.Tips,
		"title": strings.Join(strings.Fields(clean(a.Session.Title)), " "), "agents": agents, "agents_working": working, "agents_asking": asking,
		"agent": on, "conversation": root.Session.ID, "session": a.Session.ID, "branch": a.branchName(), "values": a.publishedValues(),
	}
}

// statusMark changes when the status an extension draws has changed. the count of tokens moves in steps, so a
// reply being written does not announce every word.
func (a *App) statusMark() string {
	status := a.statusSnapshot()
	status["tokens"] = status["tokens"].(int) / 256
	encoded, _ := json.Marshal(status)
	return string(encoded)
}

type commandActivity struct {
	running, waited, here int
	assistantWaited       bool
	id, title             string
	started               time.Time
}

func (a *App) commandActivity(c *conversation) commandActivity {
	var summary commandActivity
	if a.jobs == nil {
		return summary
	}

	for _, job := range a.jobs.Snapshot() {
		r := job.Record
		if !r.Finished.IsZero() {
			continue
		}
		waiting := a.waitsOn(r.ID)
		if waiting && r.Session == c.Session.ID && r.Generation == c.generation {
			summary.here++
			summary.assistantWaited = summary.assistantWaited || r.AgentRequested
			if summary.id == "" || r.Started.Before(summary.started) || r.Started.Equal(summary.started) && r.ID < summary.id {
				summary.id, summary.started, summary.title = r.ID, r.Started, r.Title
				if summary.title == "" {
					summary.title = toolName(r)
				}
			}
		}
		if toolName(r) == "" {
			summary.running++
			if waiting {
				summary.waited++
			}
		}
	}
	return summary
}
