package ui

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/runner"
	"github.com/erdajt/wraith/internal/session"
)

const (
	createKind = "conversations.create"
	sendKind   = "conversations.send"
	stopKind   = "conversations.stop"
)

// runConversations answers a package that starts, continues or stops a conversation beside the user's own.
func (a *App) runConversations(state *workspaceQueryState) tea.Cmd {
	var result map[string]string
	var err error
	before := a.shown
	cmd := a.within(a.root(), func() (cmd tea.Cmd) {
		switch state.query.Kind {
		case createKind:
			result, cmd, err = a.createConversation(state.runtime, state.query)
		case sendKind:
			result, cmd, err = a.promptConversation(state.query)
		case stopKind:
			result, err = a.haltConversation(state.query)
		}
		return cmd
	})
	if a.conversation == before {
		a.conversation = a.shown
	}
	return tea.Batch(cmd, a.deliverWorkspaceQuery(workspaceQueryMsg{state: state, data: workspaceQueryResult(state.query, result, err)}))
}

// createConversation starts a new one with its first prompt. it is saved before its parent names it, so that none is
// ever listed that cannot be opened.
func (a *App) createConversation(runtime *plugin.Runtime, query plugin.WorkspaceQuery) (map[string]string, tea.Cmd, error) {
	options, redact := query.Options, a.Variables.Redact
	if options.Parent != "" && options.Parent != a.Session.ID {
		return nil, nil, queryFailure{"resting", "that conversation is not open"}
	}
	spec := conversationSpec{
		Prompt: strings.TrimSpace(redact(options.Text)), Label: strings.TrimSpace(redact(options.Label)), Notice: redact(options.Notice.Text), Shown: redact(options.Notice.Shown),
		Fork: options.Copy, run: newRun(query),
	}
	caller, call := a.callerIn(runtime, query.Invocation)
	if caller != "" && caller != a.Session.ID {
		return nil, nil, queryFailure{"refused", "the call that asks for it was made in another conversation"}
	}
	spec.Call = call
	if err := a.canStart(spec); err != nil {
		return nil, nil, err
	}

	s := a.newConversation(spec)
	spec.savedDraft = keepDraft(&s, spec)
	if err := a.Store.Save(s); err != nil {
		return nil, nil, err
	}
	if err := a.adopt(s); err != nil {
		return nil, nil, errors.Join(err, a.Store.Forget(s.ID))
	}
	_, cmd := a.openConversation(s, spec)
	return map[string]string{"id": s.ID, "run": spec.run.ID}, cmd, nil
}

// callerIn finds the call a package acts for and the conversation that made it: one it answers in place or decides on,
// or one that works as a job.
func (a *App) callerIn(runtime *plugin.Runtime, invocation string) (caller, call string) {
	if asked := a.askedIn(invocation); asked != nil {
		return asked.Session.ID, asked.taken().Call.ID
	}
	job, _ := a.jobIn(runtime, invocation)
	return job.Session, job.CallID
}

// jobIn finds the running job a tool works as in an invocation.
func (a *App) jobIn(runtime *plugin.Runtime, invocation string) (runner.Record, bool) {
	start, err := runtime.InvocationStart(invocation)
	if err != nil || start.Binding.Kind != "tool" || a.jobs == nil {
		return runner.Record{}, false
	}
	var input struct {
		Job string `json:"job_id"`
	}
	if json.Unmarshal(start.Data, &input) != nil {
		return runner.Record{}, false
	}
	for _, job := range a.jobs.Snapshot() {
		if job.Record.ID == input.Job && job.Record.Finished.IsZero() {
			return job.Record, true
		}
	}
	return runner.Record{}, false
}

// promptConversation gives a conversation another prompt, whatever it is doing. one at rest goes on, also on screen.
func (a *App) promptConversation(query plugin.WorkspaceQuery) (map[string]string, tea.Cmd, error) {
	options, text := query.Options, strings.TrimSpace(a.Variables.Redact(query.Options.Text))
	if options.Session == a.Session.ID {
		return nil, nil, queryFailure{"refused", "the user's own conversation takes its prompts from the user"}
	}
	if c := a.background[options.Session]; c != nil {
		if c.Session.Parent != a.Session.ID {
			return nil, nil, queryFailure{"resting", "the conversation that started this one is not open"}
		}
		return a.promptWorking(c, query, text)
	}

	shown := a.shown
	if a.editing && shown.Session.ID == options.Session {
		return nil, nil, queryFailure{"busy", "the user has an editor open over that conversation"}
	}
	spec := conversationSpec{Prompt: text, Resume: options.Session, run: newRun(query)}
	if err := a.canStart(spec); err != nil {
		return nil, nil, err
	}
	s, err := a.restingConversation(options.Session, nil)
	if err != nil {
		return nil, nil, err
	}
	s.Run, spec.savedDraft = spec.run, keepDraft(&s, spec)
	if err := a.Store.Save(s); err != nil {
		return nil, nil, err
	}
	c, cmd := a.openConversation(s, spec)
	if shown.ended && shown.Session.ID == s.ID {
		a.shown, c.popup, c.inspection = c, shown.popup, shown.inspection
	}
	return map[string]string{"status": "started", "run": spec.run.ID}, cmd, nil
}

// promptWorking gives a prompt to a conversation that works. one the user set to work is the package's from then on.
func (a *App) promptWorking(c *conversation, query plugin.WorkspaceQuery, text string) (map[string]string, tea.Cmd, error) {
	status := "queued"
	if query.Options.Interrupt {
		switch status = "interrupted"; {
		case c.popup != nil:
			status = "deciding"
		case c.held != nil:
			status = "withdrawn"
		}
	}
	switch {
	case c.ended || c.ending != "":
		return nil, nil, queryFailure{"busy", "the conversation is being stopped"}
	case len(c.queued) >= maxQueued:
		return nil, nil, queryFailure{"limit", fmt.Sprintf("%d prompts are already queued", maxQueued)}
	}
	if c.run == "" {
		candidate := c.Session.Clone()
		candidate.Run = newRun(query)
		if err := a.Store.Save(candidate); err != nil {
			return nil, nil, err
		}
		c.Session, c.run = candidate, candidate.Run.ID
	}
	cmd, err := a.sendConversation(c, text, query.Options.Interrupt)
	return map[string]string{"status": status, "run": c.run}, cmd, err
}

// haltConversation ends what a conversation beside the user's own does, with its commands.
func (a *App) haltConversation(query plugin.WorkspaceQuery) (map[string]string, error) {
	id := query.Options.Session
	if id == a.Session.ID {
		return nil, queryFailure{"refused", "only the user stops their own conversation"}
	}
	c := a.background[id]
	if c == nil || c.ended {
		return map[string]string{"status": "resting"}, nil
	}
	reason := "stopped by " + plugin.PackageOf(query.Owner)
	if query.Options.Asked && query.Invocation == "" {
		reason = byUser
	}
	a.stopConversation(c, reason)
	return map[string]string{"status": "stopping"}, nil
}

// newRun is the work a package gives a conversation. one without a reason that does not run was interrupted.
func newRun(query plugin.WorkspaceQuery) *session.Run {
	return &session.Run{By: plugin.PackageOf(query.Owner), ID: session.ID()}
}

// keepDraft saves a prompt as unsent text until it is part of the conversation, unless the user left one there.
func keepDraft(s *session.Session, spec conversationSpec) *string {
	if s.Draft != "" {
		return nil
	}
	s.Draft = spec.Prompt
	return &spec.Prompt
}

// endRun writes down how the work of a package ended. what cannot be written reads as interrupted later.
func (a *App) endRun(reason, why string) {
	run := *a.Session.Run
	if run.Reason = reason; reason != "replied" {
		run.Error = why
	}
	a.Session.Run = &run
	if err := a.Store.Save(a.Session); err != nil {
		a.shown.notice = a.named(a.conversation) + ": its end was not saved: " + err.Error()
	}
}

// reported reports whether a package that is there to say so asked for the work of this conversation.
func (a *App) reported() bool {
	return a.run != "" && a.plugins != nil && a.plugins.Surfaces().Loaded(cmp.Or(a.Session.Run, &session.Run{}).By)
}

// conversationItems are the conversations that are open, and what each is doing.
func (a *App) conversationItems() []any {
	root, items := a.root(), []any{}
	for _, c := range a.conversations() {
		source := a.activity(c)
		state := "working"
		switch {
		case c.ended:
			state = "resting"
		case source.asks || c.popup != nil && c.popup.Asks != nil:
			state = "asking"
		case c == root && !source.active && !c.busy && c.admission == nil && len(c.queued) == 0:
			state = "resting"
		}
		if c.busy {
			source = activitySource{subject: c.phase, fallback: "working"}
		}
		item := map[string]any{
			"id": c.Session.ID, "parent": c.Session.Parent, "label": c.Session.Label, "title": c.Session.Title,
			"state": state, "phase": source.text(c), "on_screen": c == a.shown, "messages": len(c.Session.Messages),
		}
		if !c.ended && !c.started.IsZero() {
			item["started_ms"] = c.started.UnixMilli()
		}
		items = append(items, item)
	}
	slices.SortFunc(items, func(left, right any) int {
		return strings.Compare(left.(map[string]any)["id"].(string), right.(map[string]any)["id"].(string))
	})
	return items
}

// noteRest keeps that a conversation came to rest until packages are told, and how many of its jobs run on. each end is
// told, also two of one.
func (a *App) noteRest(reason, why string, answered bool, running int) {
	state := &a.workspaceEvents
	if len(state.rested) >= 128 {
		return
	}
	item := map[string]any{
		"id": a.Session.ID, "parent": a.Session.Parent, "reason": reason, "answered": answered, "messages": len(a.Session.Messages), "running": running, "turn": a.generation,
	}
	if a.run != "" {
		item["run"] = a.run
	}
	if !a.conversation.started.IsZero() {
		item["elapsed_ms"] = time.Since(a.conversation.started).Milliseconds()
	}
	if reason != "replied" {
		item["error"] = why
	}
	state.rested = append(state.rested, item)
	state.ends++
}
