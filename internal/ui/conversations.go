package ui

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/session"
)

const maxBackground = 8

// conversationSpec says how a conversation beside the one on screen starts. a fork asked for by a call that is still
// out ends with it.
type conversationSpec struct {
	Prompt, Notice, Label string
	Shown, Call           string
	Fork                  bool
	Resume                string
	savedDraft            *string
	direct                bool
	run                   *session.Run
}

var errNested = queryFailure{"refused", "a conversation another one started cannot start one"}

// canStart says why no conversation can be started now, or not with this prompt and label.
func (a *App) canStart(spec conversationSpec) error {
	switch {
	case a.demo:
		return queryFailure{"refused", "demo mode does not send prompts"}
	case a.conversation != a.root() && !a.onScreen() || a.root().Session.Parent != "":
		return errNested
	case a.loading:
		return queryFailure{"loading", "the model is still loading"}
	case len([]rune(spec.Label)) > plugin.MaxLabel || clean(spec.Label) != spec.Label || strings.Contains(spec.Label, "\n"):
		return fmt.Errorf("a label is one printable line of at most %d characters", plugin.MaxLabel)
	case spec.Prompt == "":
		return errors.New("a conversation needs a prompt")
	case len(a.background) >= maxBackground:
		return queryFailure{"limit", fmt.Sprintf("%d conversations are already running beside this one", maxBackground)}
	}
	return nil
}

// restingConversation loads one the user's own conversation started earlier. it follows the model of its parent unless
// it was given its own there.
func (a *App) restingConversation(id string, draft *string) (session.Session, error) {
	parent := a.root().Session
	if claim := a.claimedPrompt(); claim != nil && claim.owner.Session.ID == id && a.Prompt.String() != "" && draft == nil {
		return session.Session{}, queryFailure{"draft", "that conversation has recovered unsent input; send or clear it before resuming"}
	}

	s, err := a.Store.LoadDirectory(id, a.Directory)
	if err == nil && s.Parent != "" && s.Parent != parent.ID {
		return session.Session{}, queryFailure{"resting", "the conversation that started this one is not open"}
	}
	if err != nil || s.Parent != parent.ID || a.background[s.ID] != nil {
		return session.Session{}, queryFailure{"not_found", "this conversation has no resting conversation " + id}
	}
	if !s.OwnModel || s.Provider != parent.Provider {
		s.Model, s.OwnModel = parent.Model, false
	}
	s.Provider, s.Directory = parent.Provider, parent.Directory
	return s, nil
}

// newConversation is an empty one, or a fork that starts where the tool call that asked for it was made: the receipt
// for that call and what followed stay with the parent.
func (a *App) newConversation(spec conversationSpec) session.Session {
	parent := a.root().Session
	s := session.New(parent.Model)
	if spec.Fork {
		s = parent.Clone()
		s.ID, s.Created, s.Updated = session.ID(), time.Now().UTC(), time.Now().UTC()
		s.Draft, s.SharedRuns, s.DeliveredRuns, s.Declines, s.Children = "", nil, nil, 0, nil
		asks := func(m session.Message) bool { return m.Role == "assistant" && m.Call != nil && m.Call.ID == spec.Call }
		if i := slices.IndexFunc(s.Messages, asks); spec.Call != "" && i >= 0 {
			s.Messages = s.Messages[:i+1]
		}
		if n := len(s.Messages); n > 0 && s.Messages[n-1].Interrupted {
			s.Messages = s.Messages[:n-1]
		}
	}

	s.Run, s.Provider, s.Directory = spec.run, parent.Provider, parent.Directory
	s.Parent, s.Label, s.Title = parent.ID, spec.Label, spec.Label
	if spec.Notice != "" {
		s.Add(session.Message{Role: "notice", Content: spec.Notice, Shown: spec.Shown})
	}
	return s
}

// adopt saves a new conversation in the list of its parent.
func (a *App) adopt(s session.Session) error {
	parent := a.root()
	parent.Session.Children = append(slices.Clip(parent.Session.Children), session.Child{ID: s.ID, Name: s.Label})
	err := a.Store.Save(parent.Session)
	if err != nil {
		parent.Session.Children = parent.Session.Children[:len(parent.Session.Children)-1]
	}
	return err
}

// openConversation puts a conversation beside the one on screen and sends its prompt.
func (a *App) openConversation(s session.Session, spec conversationSpec) (*conversation, tea.Cmd) {
	parent := a.root()
	c := &conversation{
		Session: s, Client: parent.Client, Info: parent.Info,
		Variables: parent.Variables,
		label:     s.Label, began: len(s.Messages), agentStopped: true, queued: []string{spec.Prompt},
		queuedSaved: spec.savedDraft, direct: spec.direct, started: time.Now(),
	}
	if !spec.direct {
		c.given = []string{spec.Prompt}
	}
	if a.background == nil {
		a.background = map[string]*conversation{}
	}
	a.background[s.ID] = c
	if claim := a.claimedPrompt(); claim != nil && claim.owner.Session.ID == s.ID {
		a.promptClaim = nil
	}
	if spec.run != nil {
		c.run = spec.run.ID
	}

	return c, a.within(c, func() tea.Cmd {
		a.bind()
		if spec.Resume != "" {
			a.reconcileJobs()
		}
		return a.sendQueued()
	})
}

// bind gives a background conversation a client for its own session and provider on the live runtime.
func (a *App) bind(runtimes ...*plugin.Runtime) {
	c := a.Config
	if a.Session.Provider != "" {
		c.Provider = a.Session.Provider
	}
	client := a.providerClient(c, runtimes...)
	client.Client = a.Client.Client
	a.Client = client
}

// rebind follows a runtime or config change in every background conversation.
func (a *App) rebind(runtimes ...*plugin.Runtime) {
	for _, c := range a.background {
		a.within(c, func() tea.Cmd {
			a.bind(runtimes...)
			return nil
		})
	}
}

// sendConversation queues another prompt for a background conversation that has not ended.
// an interrupting prompt ends the step in progress first and goes ahead of anything queued. a dialog the user is
// looking at is theirs to answer: the prompt waits at the head of the queue and is read once they have.
func (a *App) sendConversation(c *conversation, text string, interrupt bool) (tea.Cmd, error) {
	text = strings.TrimSpace(text)
	switch {
	case c == nil || c.ended || c.ending != "":
		return nil, errors.New("the conversation has ended")
	case text == "":
		return nil, errors.New("a prompt is required")
	case len(c.queued) >= maxQueued:
		return nil, fmt.Errorf("%d prompts are already queued", maxQueued)
	}
	c.given = append(c.given, text)
	if !interrupt {
		c.queued = append(c.queued, text)
		if c.admission != nil {
			c.admission.failed = false
			return a.within(c, a.advancePrompt), nil
		}
		return a.within(c, a.sendQueued), nil
	}
	a.within(c, func() tea.Cmd { a.cancelAdmission(); return nil })
	c.queued = append([]string{text}, c.queued...)
	if c.popup != nil {
		return nil, nil
	}
	asked := c.held != nil
	cmd := a.within(c, func() tea.Cmd {
		if asked {
			var call session.Call
			if a.taken() != nil {
				call = a.taken().Call
			}
			notice := session.Message{Role: "notice", Content: withdrawn, Shown: forUser[withdrawn]}
			if a.made() != nil {
				notice, _ = a.unfinished("you were given a new task", "it was given a new task")
			}
			a.Session.Answer(call, notice)
			a.stopJobsOf(a.made(), "extension")
			a.passCall()
		}
		a.stopAgent("extension")
		a.popup = nil
		if a.cancel != nil && a.busy {
			a.cancel()
		}
		return a.sendQueued()
	})
	a.unlend()
	if asked {
		a.shown.notice = a.named(c) + " was given a new task, so what it asked you is withdrawn"
	}
	return cmd, nil
}

const withdrawn = "what was asked of the user was withdrawn before they answered, and nothing of it ran: a new task was sent in its place."

var forUser = map[string]string{
	withdrawn: "the question was withdrawn before you answered: a new task was sent in its place",
}

const byUser = "stopped by the user"

// stopConversation ends a background conversation; settle says so once nothing of it runs any more.
func (a *App) stopConversation(c *conversation, reason string) {
	if c == nil || c.ended || c.ending != "" {
		return
	}
	if c.ending = reason; reason == "" {
		c.ending = "stopped"
	}
	by := "extension"
	if reason == byUser {
		by = "user"
	}
	a.within(c, func() tea.Cmd {
		a.stopAgent(by)
		a.popup = nil
		if len(a.queued) > 0 {
			a.queuedDraft = true
			if err := a.saveConversationDraft(c, false, false); err != nil {
				a.notice = "unsent input save failed: " + err.Error() + " · open this conversation to recover it"
			}
		}
		if a.cancel != nil && a.busy {
			a.cancel()
		}
		if a.jobs != nil {
			a.jobs.CancelSession(a.Session.ID, by)
		}
		return nil
	})
	a.unlend()
}

const tellTime = 3 * time.Second

// settle ends a background conversation at its final rest, after a failed step, or once a stop has taken effect. a
// prompt that could not be sent waits for another try only while the user is looking at the conversation or a command
// of it runs. words that could not be saved when it was stopped are tried again until they are. what a package has not
// said in time about a command of a stopped conversation is told when that conversation is opened again.
func (a *App) settle() tea.Cmd {
	c := a.conversation
	if c.ended || a.unsavedDecision() {
		return nil
	}
	if why, unsent := a.unsent(); unsent && c.ending == "" && !a.onScreen() {
		if running, _ := a.resting(); running == 0 {
			a.stopConversation(c, why)
			c.failing = true
		}
	}
	if c.ending != "" && a.queuedDraft && !a.paused() && a.saveConversationDraft(c, false, false) != nil {
		a.pause()
	}
	if a.busy || a.admission != nil || a.queuedDraft && len(a.queued) > 0 || a.ownsHistory(c) || len(a.due()) > 0 {
		return nil
	}
	if a.unheard() {
		if c.ending != "" && c.unheardSince.IsZero() {
			c.unheardSince = time.Now()
		}
		if c.ending == "" || time.Since(c.unheardSince) < tellTime {
			return nil
		}
	}

	running, rests := a.resting()
	switch {
	case running > 0:
		return nil
	case c.failing:
		a.finish("failed", c.ending)
	case c.ending != "":
		a.finish("stopped", c.ending)
	case a.paused() && len(a.queued) == 0:
		a.finish("failed", a.owedWhy)
	case rests:
		a.finish(a.restReason())
	}
	return nil
}

// restReason is how the last turn of a conversation at rest ended, and why.
func (a *App) restReason() (string, string) {
	n := len(a.Session.Messages)
	switch {
	case n > 0 && a.Session.Messages[n-1].Role == "assistant" && !a.Session.Messages[n-1].Interrupted && !a.agentStopped:
		return "replied", a.notice
	case a.agentStopped && a.userStopped != "" && a.userStopped == a.generation:
		return "stopped", byUser
	}
	return "ended", a.endedWhy()
}

// noteOwnRest notes each time the user's own conversation comes to rest. it stays open, and what the assistant started
// in it may run on.
func (a *App) noteOwnRest() {
	a.within(a.root(), func() tea.Cmd {
		_, rests := a.resting()
		if rests && a.moving == a.Session.ID {
			reason, why := a.restReason()
			if reason == "ended" && a.agentStopped && a.declined != "" && a.declined == a.generation {
				reason = "declined"
			}
			a.noteRest(reason, a.Variables.Redact(why), reason == "replied", a.assistantJobs())
		}
		a.moving = ""
		if !rests {
			a.moving = a.Session.ID
		}
		return nil
	})
}

// assistantJobs counts what the assistant started in this conversation and still runs.
func (a *App) assistantJobs() int {
	if a.jobs == nil {
		return 0
	}
	running := 0
	for _, job := range a.jobs.Snapshot() {
		r := job.Record
		if r.Session == a.Session.ID && r.Finished.IsZero() && (r.Agent || r.AgentRequested) {
			running++
		}
	}
	return running
}

// endedWhy is why a conversation rests without an answer: what it was told, or else what the last step came to.
func (a *App) endedWhy() string {
	n := len(a.Session.Messages)
	if n == 0 || a.notice != a.pace || a.Session.Messages[n-1].Role != "notice" {
		return a.notice
	}
	last := a.Session.Messages[n-1]
	if e := last.Evidence; e != nil {
		if e.Stopped != "" {
			return session.Brief(e.Title, e.Tool, e.Command) + " was stopped"
		}
		return "its last step was " + session.Brief(e.Title, e.Tool, e.Command)
	}
	line, _, _ := strings.Cut(last.Content, "\n")
	return line
}

// unsent says why the prompts of the current conversation could not be sent, if that is what holds them.
func (a *App) unsent() (string, bool) {
	if a.admission != nil {
		return a.admission.why, a.admission.failed
	}
	return a.owedWhy, a.paused() && a.canContinue() && len(a.queued) > 0
}

// finish removes the current background conversation and says how its work ended. the user hears of an end without an
// answer where nobody else does.
func (a *App) finish(reason, notice string) {
	c := a.conversation
	why, n := a.Variables.Redact(notice), len(a.Session.Messages)
	a.dropCalls()
	if a.run != "" {
		a.endRun(reason, why)
	}
	a.noteRest(reason, why, n > c.began && a.Session.Messages[n-1].Role == "assistant", 0)
	delete(a.background, a.Session.ID)
	c.ended = true
	a.unlend()
	if (reason == "failed" || reason == "ended") && !a.onScreen() && !a.reported() {
		a.shown.notice = a.named(c) + " " + reason + ": " + why
	}
}

// resting reports whether the current conversation would make no further model call by itself, and how many of its
// jobs run or wait to be collected.
func (a *App) resting() (int, bool) {
	rests := !a.busy && a.admission == nil && a.taken() == nil && a.held == nil &&
		len(a.queued) == 0 && !a.pendingAgent && a.pendingPrompt == ""
	if a.owed() {
		rests = false
	}
	if a.ownsHistory(a.conversation) || len(a.due()) > 0 || a.unheard() {
		rests = false
	}

	running := 0
	if a.jobs != nil {
		for _, job := range a.jobs.Snapshot() {
			if job.Record.Session != a.Session.ID || !job.Record.Finished.IsZero() && a.unsaved[job.Record.ID] {
				continue
			}
			running++
			if _, waited := a.awaited[job.Record.ID]; waited {
				rests = false
			}
		}
	}
	return running, rests
}

// asker names the background conversation in the title of a dialog it raised.
func (a *App) asker(title string) string {
	if a.label == "" {
		return title
	}
	return a.label + " · " + title
}

// keepPartial saves the reply a conversation was in the middle of as interrupted, when the workspace closes under it.
func (a *App) keepPartial() tea.Cmd {
	if !a.busy || a.compacting || a.partial.Content == "" && a.partial.Thinking == "" {
		return nil
	}
	candidate, partial := a.Session.Clone(), a.partial
	partial.Interrupted = true
	candidate.Add(partial)
	if err := a.Store.Save(candidate); err == nil {
		a.Session = candidate
	}
	return nil
}
