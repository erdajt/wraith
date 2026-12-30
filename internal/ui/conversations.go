package ui

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/contextual"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/session"
)

const (
	maxBackground = 8
	maxLabel      = 40
	maxReport     = 64 << 10
)

// conversationSpec says how a conversation beside the one on screen starts. Resume names a saved one the
// conversation on screen started earlier; Job is the tool call it works for, and it ends when that job does. a fork
// asked for by a call that is still out ends with it.
type conversationSpec struct {
	Prompt, Notice, Label string
	Shown, Call           string
	Fork                  bool
	Resume                string
	Job                   string
	savedDraft            *string
	direct                bool
	run                   *session.Run
}

// conversationReport is what a background conversation came to; Reason is replied, ended, failed or stopped.
type conversationReport struct {
	Session, Name, Reply, Reason, Notice string
}

// text is what the model that delegated the work reads.
func (r conversationReport) text() string {
	text := spoken(r.Name, r.Session) + " " + r.Reason
	if r.Reason != "replied" && r.Notice != "" {
		text += ": " + r.Notice
	}
	reply := []rune(r.Reply)
	if len(reply) > maxReport {
		reply = append(reply[:maxReport], []rune("\n[report truncated]")...)
	}
	if len(reply) == 0 {
		return text
	}
	return text + "\n\n" + string(reply)
}

// startConversation runs a prompt beside the conversation on screen and reports once when it ends.
func (a *App) startConversation(spec conversationSpec, report func(conversationReport)) (*conversation, tea.Cmd, error) {
	spec.Prompt = strings.TrimSpace(spec.Prompt)
	if err := a.canStart(spec); err != nil {
		return nil, nil, err
	}

	var s session.Session
	var err error
	if spec.Resume != "" {
		s, err = a.restingConversation(spec.Resume, spec.savedDraft)
		if spec.Notice != "" {
			s.Add(session.Message{Role: "notice", Content: spec.Notice, Shown: forUser[spec.Notice]})
		}
	} else {
		s = a.newConversation(spec)
		err = a.adopt(s)
	}
	if err != nil {
		return nil, nil, err
	}

	c, cmd := a.openConversation(s, spec, report)
	return c, cmd, nil
}

// errNested refuses to start a conversation from one that was started itself.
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
	case len([]rune(spec.Label)) > maxLabel || clean(spec.Label) != spec.Label || strings.Contains(spec.Label, "\n"):
		return fmt.Errorf("a label is one printable line of at most %d characters", maxLabel)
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
// for that call and what followed stay with the parent. it gets a name no sibling has, unless a package names it.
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
		own := func(m session.Message) bool { return m.Evidence != nil && m.Evidence.ID == spec.Job }
		if i := slices.IndexFunc(s.Messages, own); spec.Job != "" && i >= 0 {
			s.Messages = s.Messages[:i]
		}
		if n := len(s.Messages); n > 0 && s.Messages[n-1].Interrupted {
			s.Messages = s.Messages[:n-1]
		}
	}

	label := spec.Label
	if spec.run == nil {
		label = distinct(label, parent.Children)
	}
	s.Run, s.Provider, s.Directory = spec.run, parent.Provider, parent.Directory
	s.Parent, s.Label, s.Title = parent.ID, label, label
	if spec.Notice != "" {
		s.Add(session.Message{Role: "notice", Content: spec.Notice, Shown: cmp.Or(spec.Shown, forUser[spec.Notice])})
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
func (a *App) openConversation(s session.Session, spec conversationSpec, report func(conversationReport)) (*conversation, tea.Cmd) {
	parent := a.root()
	c := &conversation{
		Session: s, Client: parent.Client, Info: parent.Info,
		Variables: parent.Variables, variableInventory: parent.variableInventory,
		label: s.Label, report: report, job: spec.Job, began: len(s.Messages), agentStopped: true, queued: []string{spec.Prompt},
		queuedSaved: spec.savedDraft, told: -1, direct: spec.direct, started: time.Now(),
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
	withdrawn:  "the question was withdrawn before you answered: a new task was sent in its place",
	userSpeaks: "you opened this conversation: from here on the agent answers you directly",
}

// stopConversation ends a background conversation; settle reports it once nothing of it runs any more.
func (a *App) stopConversation(c *conversation, reason string) {
	if c == nil || c.ended || c.ending != "" {
		return
	}
	if c.ending = reason; reason == "" {
		c.ending = "stopped"
	}
	a.within(c, func() tea.Cmd {
		a.stopAgent("extension")
		a.popup = nil
		if len(a.queued) > 0 {
			a.queuedDraft = true
			if err := a.saveConversationDraft(c, false, false); err != nil {
				a.notice = "unsent input save failed: " + err.Error() + " · watch this agent to recover it"
			}
		}
		if a.cancel != nil && a.busy {
			a.cancel()
		}
		if a.jobs != nil {
			a.jobs.CancelSession(a.Session.ID, "extension")
		}
		return nil
	})
	a.unlend()
}

// settle ends a background conversation at its final rest, after a failed step, or once a stop has taken effect. a
// prompt that could not be sent waits for another try only while the user is looking at the conversation or a command
// of it runs. words that could not be saved when it was stopped are tried again until they are.
func (a *App) settle() tea.Cmd {
	c := a.conversation
	if c.ended || a.unsavedDecision() {
		return nil
	}
	a.narrate()
	if c.job != "" && c.ending == "" && a.jobEnded(c.job) {
		a.stopConversation(c, "its task ended")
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

	running, rests := a.resting()
	n := len(a.Session.Messages)
	replied := n > 0 && a.Session.Messages[n-1].Role == "assistant" && !a.Session.Messages[n-1].Interrupted && !a.agentStopped
	switch {
	case running > 0:
		return nil
	case c.failing:
		a.finish("failed", c.ending)
	case c.ending != "":
		a.finish("stopped", c.ending)
	case a.paused() && len(a.queued) == 0:
		a.finish("failed", a.owedWhy)
	case rests && replied:
		a.finish("replied", a.notice)
	case rests && a.agentStopped && c.userStopped != "" && c.userStopped == a.generation:
		a.finish("stopped", "stopped by the user")
	case rests:
		a.finish("ended", a.notice)
	}
	return nil
}

// unsent says why the prompts of the current conversation could not be sent, if that is what holds them.
func (a *App) unsent() (string, bool) {
	if a.admission != nil {
		return a.admission.why, a.admission.failed
	}
	return a.owedWhy, a.paused() && a.canContinue() && len(a.queued) > 0
}

// finish removes the current background conversation and hands its report to whoever started it. the user hears of an
// end without an answer where nobody else does.
func (a *App) finish(reason, notice string) {
	c := a.conversation
	report := conversationReport{Session: a.Session.ID, Name: a.Session.Label, Reason: reason, Notice: a.Variables.Redact(notice)}
	if n := len(a.Session.Messages); n > c.began && a.Session.Messages[n-1].Role == "assistant" {
		report.Reply = contextual.Put(a.Session.Messages[n-1])
	}
	a.dropCalls()
	if a.run != "" {
		a.endRun(reason, report.Notice)
	}
	a.noteRest(report)
	delete(a.background, a.Session.ID)
	c.ended = true
	a.unlend()
	if c.report != nil {
		c.report(report)
	} else if (reason == "failed" || reason == "ended") && !a.onScreen() && !a.reported() {
		a.shown.notice = a.named(c) + " " + reason + ": " + report.Notice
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

// progressMark starts every line a conversation writes about its own steps, so its report can be told apart from them.
const progressMark = "┆ "

// narrate writes one line for each new step of a background conversation into its job's output,
// where tools and the jobs list read how far it is. its final reply is left to the report.
func (a *App) narrate() {
	c := a.conversation
	if c.progress == nil || c.told < 0 || c.told >= len(a.Session.Messages) {
		return
	}
	var lines []string
	for _, m := range a.Session.Messages[c.told:] {
		step := ""
		switch {
		case m.Notice():
			step = m.Activity().Headline
		case m.Role == "user":
			step = "prompt: " + m.Content
		case makesRequest(m):
			step = contextual.DisplayContent(contextual.Put(m))
		}
		if step = strings.Join(strings.Fields(clean(a.Variables.Redact(step))), " "); step == "" {
			continue
		}
		if cut := []rune(step); len(cut) > 200 {
			step = string(cut[:199]) + "…"
		}
		lines = append(lines, progressMark+step)
	}
	c.told = len(a.Session.Messages)
	if len(lines) > 0 {
		c.progress(strings.Join(lines, "\n"))
	}
}

// spoken is how a started conversation is named to the assistant: by its name, and by the start of its id
// only when it was saved before conversations had names.
func spoken(name, id string) string {
	if name != "" {
		return "agent " + strconv.Quote(name)
	}
	return "conversation " + id[:min(len(id), 8)]
}

// distinct returns a name no sibling has: the one asked for, numbered when it is taken, "agent" when none was given.
func distinct(name string, siblings []session.Child) string {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "agent"
	}
	taken := func(candidate string) bool {
		return slices.ContainsFunc(siblings, func(s session.Child) bool { return strings.EqualFold(s.Name, candidate) })
	}
	candidate := name
	for n := 2; taken(candidate); n++ {
		suffix := " " + strconv.Itoa(n)
		base := []rune(name)
		candidate = string(base[:min(len(base), maxLabel-len(suffix))]) + suffix
	}
	return candidate
}

// agentNamed finds a conversation this one started by the name it was given, by its id or the id of the job it
// works under, or by the first characters of either id. it returns the conversation's id.
// a conversation saved before agents had names is still reached by its whole id.
func (a *App) agentNamed(name string) (string, error) {
	name = strings.TrimSpace(name)
	agents := a.root().Session.Children
	for _, agent := range agents {
		if strings.EqualFold(agent.Name, name) || agent.ID == name {
			return agent.ID, nil
		}
	}
	matches := map[string]bool{}
	prefix := len(name) >= 6 && strings.Trim(name, "0123456789abcdef") == ""
	for _, agent := range agents {
		if prefix && strings.HasPrefix(agent.ID, name) {
			matches[agent.ID] = true
		}
	}
	for id, c := range a.background {
		if c.Session.Parent == a.root().Session.ID && !c.ended && (c.job == name || prefix && strings.HasPrefix(c.job, name)) {
			matches[id] = true
		}
	}
	switch {
	case len(matches) == 1:
		for id := range matches {
			return id, nil
		}
	case len(matches) > 1:
		return "", errors.New("several agents of this conversation match " + strconv.Quote(name) + "; use the agent's name")
	case len(agents) == 0 && len(name) == 24 && prefix:
		return name, nil
	}
	names := make([]string, len(agents))
	for i, agent := range agents {
		names[i] = strconv.Quote(agent.Name)
	}
	if len(names) == 0 {
		return "", errors.New("this conversation has started no agents")
	}
	return "", errors.New("this conversation has no agent " + strconv.Quote(name) + "; its agents are " + strings.Join(names, ", "))
}
