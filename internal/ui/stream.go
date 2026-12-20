package ui

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/contextual"
	"github.com/erdajt/wraith/internal/provider"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/store"
	"github.com/erdajt/wraith/internal/vim"
)

// maxQueued bounds the prompts that wait for one model call, so a repeating key or extension cannot grow them without end.
const maxQueued = 32

// submit dispatches commands or persists a prompt after privacy and context-budget checks.
// prompts still queued were written first, so they are sent first, in the same save.
// nothing of the old turn is given up until the new one is saved.
func (a *App) submit() tea.Cmd {
	draft := a.Prompt.String()
	text := strings.TrimSpace(draft)
	if text == "" {
		return nil
	}
	if strings.HasPrefix(text, "/") {
		line := strings.TrimLeftFunc(draft, unicode.IsSpace)
		return a.submitCommand(line, commandInputPrompt)
	}

	if name, _, assignment := strings.Cut(text, "="); assignment && !strings.ContainsAny(strings.TrimSpace(name), " \t\n") {
		if a.demo {
			a.notice = "private variable changes are unavailable in demo mode"
			return nil
		}
		a.Prompt = vim.New()
		return a.environmentCommand("set "+text, false)
	}

	if a.loading {
		a.notice = "model is loading · draft retained"
		return nil
	}
	if a.demo {
		a.notice = "demo mode does not send prompts"
		return nil
	}
	if a.home != nil && a.onScreen() {
		return a.tell(text)
	}
	if a.busy {
		if len(a.queued) >= maxQueued {
			a.notice = fmt.Sprintf("%d prompts are already queued · draft retained", maxQueued)
			return nil
		}
		a.queued = append(a.queued, text)
		if saved := a.queuedPromptClaim(); saved != nil {
			a.queuedSaved = saved
		}
		a.rememberInput(text)
		a.Prompt = vim.New()
		a.promptClaim = nil
		a.notice = "prompt queued · sent with the next model call · press " + a.Config.Keys["cancel"] + " to edit it"
		return nil
	}

	if !a.saveDecision() {
		return nil
	}
	if err := a.refreshVariables(); err != nil {
		a.notice = err.Error()
		return nil
	}

	probe, _, _ := a.pendingEvidence()
	released := a.releaseAwaited(&probe)
	a.takeQueued(&probe)
	switch {
	case a.proposal != nil && a.proposal.revising:
		probe.Messages = append(probe.Messages, a.revision(*a.proposal))
	case a.wanted() != nil && a.wanted().asks && !a.wanted().settled:
		probe.Messages = append(probe.Messages, session.Message{Role: "notice", Content: "the file the last tool call asked to read was not given to you: the user sent a new prompt before deciding on it.", Shown: "the file was not shared: you sent a prompt first"})
	case a.offered() != nil && !a.offered().settled:
		probe.Messages = append(probe.Messages, session.Message{Role: "notice", Content: "the change the last tool call asked for was not made: the user sent a new prompt before deciding on it.", Shown: "the change was not made: you sent a prompt first"})
	case a.pendingTool != nil && a.call != nil:
		probe.Messages = append(probe.Messages, session.Message{Role: "notice", Content: "the last tool call was made, but its reply was not kept: the user sent a new prompt first.", Shown: "the last tool call's reply was not kept: you sent a prompt first"})
	case a.proposal != nil && a.proposal.Continue || a.pendingTool != nil:
		probe.Messages = append(probe.Messages, session.Message{Role: "notice", Content: "the last request was not run: the user sent a new prompt before deciding on it.", Shown: "the last request was not run: you sent a prompt first"})
	}
	probe.Messages = append(probe.Messages, session.Message{Role: "user", Content: text})
	if _, err := a.chatBudget(probe); err != nil {
		a.notice = err.Error()
		var overflow *provider.ContextError
		if !errors.As(err, &overflow) {
			return nil
		}
		a.pendingPrompt = text
		if a.compactsUnasked() {
			return a.startCompact()
		}
		a.popup = &menu{Kind: "overflow", Title: "compact before sending?", Items: compactChoices(item{"yes · compact and keep this draft", "yes", ""}, item{"no · keep draft without sending", "no", ""})}
		return nil
	}

	probe.Draft = ""
	if probe.Title == "untitled" {
		probe.Title = firstWords(text)
	}
	if err := a.Store.Save(probe); err != nil {
		a.notice = err.Error()
		return nil
	}
	submission := &chatSubmission{
		Session: probe.ID, From: len(a.Session.Messages), Messages: probe.Clone().Messages,
		Draft: strings.Join(append(slices.Clone(a.queued), draft), "\n\n"),
	}
	a.Session, a.queued = probe, nil
	a.queuedSaved, a.promptClaim = nil, nil
	a.rememberInput(text)
	a.Prompt = vim.New()
	a.agentReads, a.pendingTool, a.further = 0, nil, nil
	a.agentSteps, a.cuts = 0, 0
	a.generation, a.agentStopped = session.ID(), false
	a.proposal, a.pendingAgent = nil, false
	a.dropHeld()
	for _, id := range released {
		delete(a.awaited, id)
	}
	return a.startChatSubmission(submission)
}

// sendQueued starts a turn for prompts queued while the conversation was taken, once nothing else holds it.
// an open dialog is answered first, and a tool reply never gets here, because its own model call carries the queue.
// a request that could not even be shown is superseded, as a submitted prompt supersedes it.
func (a *App) sendQueued() tea.Cmd {
	if len(a.queued) == 0 || !a.canContinue() {
		return nil
	}
	if a.paused() {
		return nil
	}
	if err := a.refreshVariables(); err != nil {
		a.notice = err.Error()
		a.pause()
		return nil
	}

	probe, _, _ := a.pendingEvidence()
	a.releaseAwaited(&probe)
	a.takeQueued(&probe)
	if _, err := a.chatBudget(probe); err != nil {
		a.notice = err.Error()
		var overflow *provider.ContextError
		if !errors.As(err, &overflow) {
			a.pause()
			return nil
		}
		if a.compactsUnasked() {
			cmd := a.startCompact()
			if !a.busy {
				a.pause()
			}
			return cmd
		}
		return a.raise("compaction", func() tea.Cmd {
			if len(a.queued) == 0 {
				return nil
			}
			a.popup = &menu{Kind: "overflow", Title: "compact before sending the queued prompt?", Items: compactChoices(item{"yes · compact and send", "yes", ""}, item{"no · return it to the draft", "no", ""})}
			return nil
		})
	}

	a.proposal = nil
	a.generation, a.agentStopped = session.ID(), false
	return a.continueEvidence()
}

// takeQueued moves the queued prompts into a conversation as user messages and reports whether there were any.
func (a *App) takeQueued(candidate *session.Session) bool {
	spoken := func(m session.Message) bool { return m.Role == "notice" && m.Content == userSpeaks }
	if a.direct && len(a.queued) > 0 && !slices.ContainsFunc(candidate.Messages, spoken) {
		candidate.Messages = append(candidate.Messages, session.Message{Role: "notice", Content: userSpeaks, Shown: forUser[userSpeaks]})
	}
	for _, text := range a.queued {
		candidate.Messages = append(candidate.Messages, session.Message{Role: "user", Content: text})
		if candidate.Title == "untitled" {
			candidate.Title = firstWords(text)
		}
	}
	return len(a.queued) > 0
}

// restoreQueued returns queued prompts to the draft, ahead of anything typed since, so nothing unsent is lost.
// offscreen words stay queued; a cancelled replacement holds them until their owner is shown again.
func (a *App) restoreQueued() {
	if len(a.queued) == 0 {
		return
	}
	replacing := len(a.deferred)
	a.deferred = slices.DeleteFunc(a.deferred, func(d deferredChange) bool { return d.replace })
	if !a.onScreen() {
		a.queuedDraft = a.queuedDraft || len(a.deferred) < replacing || a.decision != nil
		return
	}
	claim := a.claimedPrompt()
	if a.Prompt.String() != "" && (claim != nil && claim.owner != a.conversation || a.Session.Parent != "" && a.queuedDraft && claim == nil) {
		a.queuedDraft = true
		a.notice = "queued input retained · finish or clear this draft, then watch this conversation again"
		return
	}
	if claim != nil && claim.owner != a.conversation {
		a.promptClaim = nil
	}

	text := strings.Join(a.queued, "\n\n")
	if draft := a.Prompt.String(); draft != "" {
		text += "\n\n" + draft
	}
	a.Prompt.Set(text)
	if a.queuedSaved != nil || a.Session.Parent != "" && a.queuedDraft {
		saved := ""
		if a.queuedSaved != nil {
			saved = *a.queuedSaved
		}
		a.promptClaim = &promptClaim{owner: a.conversation, buffer: a.Prompt, saved: saved}
	}
	a.queued = nil
	a.queuedSaved = nil
	a.queuedDraft = false
}

// startChat prepares session context and starts a cancellable response stream with corrective retries.
func (a *App) startChat() tea.Cmd {
	return a.startChatSubmission(nil)
}

// startChatSubmission retains the submitted draft until transformed context has passed validation.
// thinking is checked before anything is added, so a call that cannot start leaves no trace when retried.
// a call the user did not just submit never snapshots a shell pane they are typing in.
func (a *App) startChatSubmission(submission *chatSubmission) tea.Cmd {
	if a.unsavedDecision() {
		return nil
	}
	if a.onScreen() && a.loading {
		a.notice = "model is loading"
		if submission == nil {
			a.modelWait = a.Session.ID + "/" + a.generation
			a.notice = "model is loading · the assistant continues when it is ready"
		}
		return nil
	}
	if a.demo {
		return nil
	}
	if err := a.refreshVariables(); err != nil {
		a.notice = err.Error()
		return nil
	}

	think, err := a.Info.Think(a.Config.Thinking)
	if err != nil && !a.onScreen() {
		think, err = a.Info.Think("auto")
	}
	if err != nil {
		a.notice = err.Error() + "; /retry after changing /think"
		return nil
	}
	if a.Config.Execution.SharesShells() && a.onScreen() && (submission != nil || !a.shellFocused()) {
		if err := a.syncTerminalEvidence(); err != nil {
			a.notice = err.Error()
			return nil
		}
	}
	if _, err = a.chatBudget(a.Session); err != nil {
		a.notice = err.Error()
		var overflow *provider.ContextError
		if !errors.As(err, &overflow) {
			return nil
		}
		a.pendingAgent = true
		if a.compactsUnasked() {
			return a.startCompact()
		}
		ask := func() tea.Cmd {
			a.popup = &menu{Kind: "overflow", Title: "compact before continuing?", Items: compactChoices(item{"yes", "yes", "archive and compact"}, item{"no", "no", "keep context without sending"})}
			return nil
		}
		if submission != nil {
			return ask()
		}
		return a.raise("compaction", ask)
	}

	timeout, _ := time.ParseDuration(a.Config.Timeout)
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	a.cancel = cancel
	a.busy = true
	a.compacting = false
	a.partial = session.Message{Role: "assistant"}
	a.phase = "connecting"

	req := a.chatRequest(a.Session, think)
	client, owner := a.Client, a.conversation
	a.streamStopped = false
	a.streamSerial++
	a.startDrafts(nil)
	serial := a.streamSerial

	go func() {
		defer cancel()

		r, e := client.ChatWithRepair(ctx, req, func(update provider.StreamUpdate) {
			select {
			case a.events <- streamMsg{owner: owner, Serial: serial, Chunk: update.Chunk, Retry: update.Retry, Problem: update.Problem, Rejected: update.Rejected, Reconciled: update.Reconciled}:
			case <-ctx.Done():
			case <-a.done:
			}
		})
		a.post(streamMsg{owner: owner, Serial: serial, Chunk: r, Final: true, Err: e, Submission: submission})
	}()
	return a.next()
}

// receive applies current stream events, persists completed responses and schedules follow-up actions.
// what the user changed meanwhile applies once the reply is stored, before anything the reply leads to.
// nothing is sent on top of a reply that failed: queued prompts return to the draft.
// a provider that says when thinking starts is timed from there, any other from its first thinking text.
func (a *App) receive(m streamMsg) tea.Cmd {
	if m.Serial != a.streamSerial {
		return nil
	}

	if a.streamStopped {
		if !m.Final {
			return a.next()
		}
		m.Err = context.Canceled
	}

	if m.Retry > 0 {
		a.endDrafts("rejected", a.partial.Content)
		a.startDrafts(a.drafts)
		a.partial = session.Message{Role: "assistant"}
		a.phase = fmt.Sprintf("retrying %d/3 · %s", m.Retry, m.Problem)
		a.notice = a.phase

		if m.Rejected.Content != "" || m.Rejected.Thinking != "" {
			rejected := m.Rejected
			rejected.Interrupted = true
			attempt := session.Session{Version: 1, ID: a.Session.ID, Model: a.Session.Model, Provider: a.Session.Provider, Directory: a.Directory, Title: fmt.Sprintf("rejected response · retry %d · %s", m.Retry, m.Problem), Messages: []session.Message{rejected}}
			if _, err := (store.Store{Root: filepath.Join(a.Paths.Cache, "repairs")}).Archive(attempt); err != nil {
				a.notice += " · attempt cache: " + err.Error()
			}
		}
		return a.next()
	}

	if !m.Final {
		a.partial.Content += m.Chunk.Message.Content
		a.partial.Thinking += m.Chunk.Message.Thinking
		switch {
		case m.Chunk.Message.Thinking != "" || m.Chunk.Thinks:
			a.phase = "thinking"
		case m.Chunk.Stage == "":
			a.phase = "responding"
		case !strings.HasPrefix(a.phase, "retrying"):
			a.phase = m.Chunk.Stage
		}
		if m.Chunk.Thinks || m.Chunk.Message.Thinking != "" && a.thinkingSince.IsZero() {
			a.partial.Thought, a.thinkingSince = max(a.partial.Thought, 1), time.Now()
		} else if m.Chunk.Message.Content != "" && !a.thinkingSince.IsZero() {
			a.partial.Thought, a.thinkingSince = max(1, time.Since(a.thinkingSince).Milliseconds()), time.Time{}
		}
		return tea.Batch(a.next(), a.takeDrafts(m))
	}

	status, content := "generated", a.partial.Content
	if m.Err != nil {
		status = "failed"
		if errors.Is(m.Err, context.Canceled) {
			status = "cancelled"
		}
	} else if m.Chunk.Reason == "length" {
		status = "cutoff"
	}
	if (a.drafts == nil || !a.drafts.native) && m.Chunk.Message.Content != "" && strings.HasPrefix(m.Chunk.Message.Content, a.partial.Content) {
		content = m.Chunk.Message.Content
	}
	a.endDrafts(status, content)
	a.busy = false
	a.cancel = nil
	thought := a.partial.Thought
	if !a.thinkingSince.IsZero() {
		thought, a.thinkingSince = max(1, time.Since(a.thinkingSince).Milliseconds()), time.Time{}
	}
	var overflow *provider.ContextError
	if errors.As(m.Err, &overflow) && a.partial.Content == "" && a.partial.Thinking == "" && m.Chunk.Message.Content == "" && m.Chunk.Message.Thinking == "" {
		return a.recoverTransformedBudget(m)
	}

	if m.Err != nil {
		if m.Chunk.Message.Content != "" || m.Chunk.Message.Thinking != "" {
			a.partial = m.Chunk.Message
		}
		a.partial.Interrupted = true
		if a.decision == nil || !a.decision.revising {
			a.restoreQueued()
			a.notice = m.Err.Error() + " · /retry"
		} else {
			a.notice = "generation stopped · send your revised instructions to continue"
		}
	} else {
		a.partial = m.Chunk.Message
		a.notice = fmt.Sprintf("%.1f tokens/s · %d output tokens", m.Chunk.Usage(0).TokensPerSecond, m.Chunk.EvalCount)
	}
	cut := m.Err == nil && m.Chunk.Reason == "length"

	a.partial.Content = contextual.RedactActions(a.partial.Content, a.Variables.Redact, a.Session.RunIDs())
	a.partial.Thinking = a.Variables.Redact(a.partial.Thinking)
	if strings.TrimSpace(a.partial.Thinking) == "" {
		a.partial.Thinking = ""
	}
	if a.partial.Thought == 0 {
		a.partial.Thought = thought
	}
	if a.partial.Content != "" || a.partial.Thinking != "" {
		a.Session.Messages = append(a.Session.Messages, a.partial)
		if a.onScreen() {
			for _, view := range a.windows {
				if view.follow {
					view.selected = len(a.Session.Messages) - 1
				}
			}
		}
	}
	inputEstimate, _ := a.Client.Estimate(a.chatRequest(a.SessionWithoutLastAssistant(), nil))
	a.Session.Usage = m.Chunk.Usage(inputEstimate)
	a.learnWindow(m.Chunk.Window)
	a.partial = session.Message{}
	if a.decision != nil && !a.decision.recorded {
		a.Session.Messages = append(a.Session.Messages, a.decision.message())
		a.decision.recorded = true
	}
	if err := a.Store.Save(a.Session); err != nil {
		a.notice = "save failed: " + err.Error()
		if a.unsavedDecision() {
			a.restoreQueued()
			a.notice += " · send a prompt or /retry to save and continue"
		}
		return nil
	}
	a.decision = nil
	changed := a.applyDeferred(false)
	if m.Err != nil {
		return changed
	}
	a.further = nil
	if cut {
		return tea.Batch(changed, a.resumeCut())
	}
	a.cuts = 0
	for _, block := range m.Chunk.Further {
		a.further = append(a.further, contextual.RedactActions(block, a.Variables.Redact, a.Session.RunIDs()))
	}
	acted := a.act(m)
	if !a.busy && a.pendingTool == nil && a.proposal == nil && a.call == nil && a.held == nil {
		a.startTitle()
	}
	return tea.Batch(changed, acted)
}

const cutResumes = 3

// resumeCut takes up a reply the provider ended for length; what such a reply asks for is not acted on, as a
// request in it may be half written. a reply limit the user set ends the reply there. with none the reply ran
// out of room, so the model is told where it stopped and called again: that call finds the context full and
// compacts it first, unasked or after the user's answer, and the reply goes on from the memory and the turns kept.
// after cutResumes replies cut in a row the turn ends: a model that fills every context it is given is not
// called for ever.
func (a *App) resumeCut() tea.Cmd {
	a.proposal, a.pendingTool = nil, nil
	if a.Config.ReplyLimit > 0 {
		a.notice += fmt.Sprintf(" · the reply ended at the reply limit of %d tokens · /set reply_limit 0 removes the limit", a.Config.ReplyLimit)
		return nil
	}
	if a.cuts >= cutResumes {
		a.agentStopped = true
		a.unanswered(fmt.Sprintf("the reply was cut for length %d times in a row and was not taken up again. the turn has ended and continues when the user sends a prompt.", a.cuts+1),
			fmt.Sprintf("the reply ran out of room %d times in a row · send a prompt to go on", a.cuts+1), "the reply keeps running out of room · send a prompt or /retry to continue")
		return nil
	}

	a.cuts++
	a.unanswered("your reply above was cut off: it ran out of room. continue from exactly where it stopped, without repeating what is already written. a request that was being written when it was cut was not made: make it again if it is still needed.", "the reply ran out of room and is taken up where it stopped", "the reply ran out of room · continuing")
	return a.continueEvidence()
}

// act takes up what a finished reply asks for: a tool call, a command request, or a compaction that is due.
// a request belongs to the reply that made it, so one that never reached a dialog ends here.
// what the reply leads to is asked once the user's input is free; the approval follows the compaction answer.
func (a *App) act(m streamMsg) tea.Cmd {
	a.proposal = nil

	{
		tool, err := contextual.RequestedTool(m.Chunk.Message.Content)
		if err != nil {
			a.notice = "tool request rejected: " + err.Error()
			return nil
		}
		if tool != nil {
			a.pendingTool = tool
			return a.runPendingTool()
		}
	}

	{
		request, err := contextual.RequestedCommand(m.Chunk.Message.Content)
		if err != nil {
			a.notice = "command request rejected: " + err.Error()
			return nil
		}
		if request != nil {
			if a.outOfSteps() {
				a.overBudget("requested command")
				return nil
			}
			a.proposal = &proposal{Command: request.Command, Reason: request.Reason, Title: request.Title, Text: request.Command, Language: "sh", Source: "model", Continue: true, Background: request.Background, Notify: request.Notify}
		}
	}

	switch contextual.Decision(a.compactMode(), a.Session.Declines, a.chatUsed() >= int(float64(a.contextLimit())*a.Config.Compact.Threshold)) {
	case "compact":
		return a.startCompact()
	case "ask":
		return a.raise("compaction", func() tea.Cmd {
			a.popup = &menu{Kind: "compact", Title: fmt.Sprintf("context threshold reached · %d/3 declines", a.Session.Declines), Items: compactChoices(item{"yes · archive and compact", "yes", ""}, item{"no · ask after the next response", "no", ""})}
			return nil
		})
	}

	if a.proposal != nil {
		return a.offer()
	}
	return nil
}

// SessionWithoutLastAssistant copies the session without its final assistant message for input-usage estimation.
func (a *App) SessionWithoutLastAssistant() session.Session {
	s := a.Session.Clone()
	if n := len(s.Messages); n > 0 && s.Messages[n-1].Role == "assistant" {
		s.Messages = s.Messages[:n-1]
	}
	return s
}

// next arms the one reader of model-work events; a second reader could deliver two events of one reply out of order.
func (a *App) next() tea.Cmd {
	if a.reading {
		return nil
	}
	a.reading = true
	return a.listen()
}

// listen waits for a model-work event or application shutdown.
func (a *App) listen() tea.Cmd {
	return func() tea.Msg {
		select {
		case m := <-a.events:
			return workMsg{m}
		case <-a.done:
			return nil
		}
	}
}

// post delivers a model-work event unless the application has closed.
func (a *App) post(m tea.Msg) {
	select {
	case a.events <- m:
	case <-a.done:
	}
}
