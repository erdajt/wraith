package ui

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/config"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/vim"
)

// root is the conversation the user works in: the one on screen, or the one they left to look at another it started.
// those belong to it, whichever of them is on screen.
func (a *App) root() *conversation {
	if a.home != nil {
		return a.home
	}
	return a.shown
}

// beside lists every live conversation that is not on screen: the user's own while they look at another, and those
// nobody is looking at.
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

// show puts a conversation on screen. the user's own keeps working beside it, and so does every other. private values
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

// watch puts a conversation the user's own started on screen, working or at rest, so the user reads it as it
// writes and talks to it themselves. the user's own conversation answers to its id.
func (a *App) watch(id string) tea.Cmd {
	root := a.root()
	switch {
	case a.conversation != a.shown || a.editing:
		a.notice = "finish what is open first"
		return nil
	case id == "" || id == root.Session.ID:
		a.show(root)
		a.notice = "back in your conversation"
		if a.queuedDraft {
			a.restoreQueued()
		}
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
			a.notice = "this conversation has started no " + id
			return nil
		}
		c = &conversation{
			Session: saved, Client: root.Client, Info: root.Info,
			Variables: root.Variables,
			label:     saved.Label, began: len(saved.Messages), agentStopped: true, ended: true,
		}
	}
	a.popup = nil
	a.show(c)
	a.notice = a.named(c) + " · " + a.standing(c) + " · what you send goes to it"
	if a.queuedDraft {
		a.restoreQueued()
	}
	a.recoverPrompt()
	return a.openValues()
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

// tell gives the conversation on screen that is not the user's own what the user typed. a working one takes it with
// its next model call, as the user's own does; one at rest is woken with it. packages hear from direct that the user
// writes to it.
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
	spec := conversationSpec{Prompt: strings.TrimSpace(text), Resume: resting.Session.ID, savedDraft: a.queuedPromptClaim(), direct: true}
	cmd := a.within(a.home, func() (start tea.Cmd) {
		var s session.Session
		if err = a.canStart(spec); err == nil {
			s, err = a.restingConversation(spec.Resume, spec.savedDraft)
		}
		if err == nil {
			woken, start = a.openConversation(s, spec)
		}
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

// ownOnly refuses, while another conversation is on screen, a command that changes the user's own or the provider.
// /model is that conversation's own there, and so is /retry for a prompt of it that could not be sent.
func (a *App) ownOnly(name string) bool {
	beside := slices.ContainsFunc(commandSpecs, func(spec commandSpec) bool { return spec.Name == name && spec.Anywhere })
	if beside || name == "retry" && a.admission != nil && a.admission.failed {
		return true
	}
	return a.atHome(name)
}

// atHome refuses a command of the user's own conversation while another is on screen.
func (a *App) atHome(name string) bool {
	if a.home != nil {
		a.notice = "/" + name + " belongs to your own conversation · /resume returns to it"
	}
	return a.home == nil
}

// place names the conversation on screen and what it does, for the top of the screen, when it is not the user's own.
func (a *App) place() string {
	if a.home == nil {
		return ""
	}
	return a.named(a.shown) + " · " + a.standing(a.shown)
}

// started reports whether the user's conversation started another one and still knows it.
func (a *App) started(id string) bool {
	if c := a.background[id]; c != nil {
		return c.Session.Parent == a.root().Session.ID
	}
	return slices.ContainsFunc(a.root().Session.Children, func(agent session.Child) bool { return agent.ID == id })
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
	if m := a.previewMenu(); m != nil && m.Preview.commandMode {
		return "COMMAND"
	}
	if b := a.laidOver(); b != nil {
		return b.Status()
	}
	if _, typing := a.typing(); typing {
		return "COMMAND"
	}
	if a.focus != "chat" {
		return a.editingMode(a.Prompt)
	}
	if _, shell := a.shell(); shell != nil {
		return "TERMINAL"
	}
	if view := a.focusedSurfaceView(); view != nil {
		return a.editingMode(view.reader.Buffer)
	}
	if a.visualMode != "" {
		return strings.ToUpper(a.visualMode)
	}
	return "NORMAL " + a.chatCount
}

// editingMode is the mode of a buffer, and the macro that is being recorded.
func (a *App) editingMode(b *vim.Buffer) string {
	if letter := a.macros.Recording(); letter != "" {
		return strings.TrimSpace(b.Status()) + " · recording " + letter
	}
	return b.Status()
}

// statusSnapshot is what an extension that draws a status line reads: where the user is, and what the model is and has
// used.
func (a *App) statusSnapshot() map[string]any {
	mode, label := a.modeName(), ""
	if a.home != nil {
		label = a.named(a.shown)
	}
	jobs := a.commandActivity(a.shown)
	activity := a.shown.activity(jobs)
	p := a.palette()
	muted := p.Muted
	if muted == config.Faint {
		muted = "default"
	}
	background := "theme"
	if p.Inherits() {
		background = "inherit"
	}
	return map[string]any{
		"palette":          map[string]any{"bg": p.Ink, "fg": p.FG, "muted": muted, "accent": p.Accent, "second": p.Second, "border": p.Border, "warn": p.Warn, "variable": p.Variable},
		"background":       background,
		"working":          activity.active,
		"latest_user":      a.latestUserStatus(),
		"activity":         activity.text(a.shown),
		"commands_running": jobs.running, "commands_waited": jobs.waited,
		"mode": mode, "focus": a.focus, "provider": a.Config.Provider, "model": a.Session.Model,
		"thinking": a.Config.Thinking, "connected": a.connected,
		"tokens": a.chatShown(), "context": a.contextLimit(), "busy": a.busy, "phase": a.phase, "queued": len(a.queued),
		"provider_kind": a.Config.Providers[a.Config.Provider].Kind, "width": a.width, "tips": a.Config.Tips,
		"title": strings.Join(strings.Fields(clean(a.Session.Title)), " "),
		"label": label, "conversation": a.root().Session.ID, "session": a.Session.ID, "values": a.publishedValues(),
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
	id, title, call       string
	started               time.Time
}

// commandActivity counts the jobs that run. call names the one a call of the conversation has out.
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
		title := cmp.Or(r.Title, toolName(r), r.Command)
		if call := c.made(); call != nil && slices.Contains(call.jobs, r.ID) {
			summary.call = title
		}
		waiting := a.waitsOn(r.ID)
		if waiting && r.Session == c.Session.ID && r.Generation == c.generation {
			summary.here++
			if summary.id == "" || r.Started.Before(summary.started) || r.Started.Equal(summary.started) && r.ID < summary.id {
				summary.id, summary.started, summary.title = r.ID, r.Started, title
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
