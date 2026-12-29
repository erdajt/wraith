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
	if a.busy || a.admission != nil && a.admission.directAt >= 0 {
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
		if a.admission != nil {
			a.admission.failed = false
			return a.readPromptHistory()
		}
		return nil
	}

	if !a.saveDecision() {
		return nil
	}
	if err := a.refreshVariables(); err != nil {
		a.notice = err.Error()
		return nil
	}

	if len(a.queued) >= maxQueued {
		a.notice = fmt.Sprintf("%d prompts are already queued · draft retained", maxQueued)
		return nil
	}
	probe, _ := a.promptCandidate(len(a.queued), text)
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

	a.cancelAdmission()
	a.admission = &promptAdmission{session: a.Session.ID, directAt: len(a.queued), rawDraft: draft, newTurn: true}
	a.queued = append(a.queued, text)
	if saved := a.queuedPromptClaim(); saved != nil {
		a.queuedSaved = saved
	}
	a.rememberInput(text)
	a.Prompt = vim.New()
	a.promptClaim = nil
	a.notice = "preparing prompt · " + a.Config.Keys["cancel"] + " returns it to the draft"
	a.admission.notice = a.notice
	return a.readPromptHistory()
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

	a.admission = &promptAdmission{session: a.Session.ID, directAt: -1, newTurn: true}
	return a.readPromptHistory()
}

// takeQueued moves the queued prompts into a conversation as user messages and reports whether there were any.
func (a *App) takeQueued(candidate *session.Session) bool {
	spoken := func(m session.Message) bool { return m.Role == "notice" && m.Content == userSpeaks }
	if a.direct && len(a.queued) > 0 && !slices.ContainsFunc(candidate.Messages, spoken) {
		candidate.Share(session.Message{Role: "notice", Content: userSpeaks, Shown: forUser[userSpeaks]})
	}
	for _, text := range a.queued {
		candidate.Add(session.Message{Role: "user", Content: text})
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
	if a.historyWork != nil {
		a.owe()
		return nil
	}
	if a.admission != nil || a.unsavedDecision() {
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
			case a.events <- streamMsg{owner: owner, Serial: serial, Chunk: update.Chunk, Retry: update.Retry, Problem: update.Problem, Rejected: update.Rejected}:
			case <-ctx.Done():
			case <-a.done:
			}
		})
		a.post(streamMsg{owner: owner, Serial: serial, Chunk: r, Final: true, Err: e, Submission: submission})
	}()
	if submission != nil && submission.From == 0 && a.Config.Animations && a.onScreen() && a.lastEmblem.owner == owner {
		if pane, visible := a.emblemPane(a.lastEmblem); visible {
			owner.workingSince = a.frame
			a.handoff = &emblemHandoff{emblemOrigin: a.lastEmblem, start: time.Now(), serial: serial, pane: pane}
			return tea.Batch(a.next(), a.handoff.next())
		}
	}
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
			attempt := session.Session{ID: a.Session.ID, Model: a.Session.Model, Provider: a.Session.Provider, Directory: a.Directory, Title: fmt.Sprintf("rejected response · retry %d · %s", m.Retry, m.Problem), Messages: []session.Message{rejected}}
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
	if m.Chunk.Message.Content != "" && strings.HasPrefix(m.Chunk.Message.Content, a.partial.Content) {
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
		if m.Chunk.Note != "" {
			a.notice = m.Chunk.Note + " · " + a.notice
		}
	}
	cut := m.Err == nil && m.Chunk.Reason == "length"

	var calls []session.Call
	var refused error
	if m.Err == nil && !cut {
		calls = m.Chunk.Calls
	}
	a.partial.Call = nil
	if len(calls) > 0 {
		a.partial.Call = calls[0].Clone()
		a.partial.Call.ID = "call_" + session.ID()
	}
	a.partial = contextual.RedactAnswer(a.partial, a.Variables.Redact, a.Session.RunIDs())
	a.partial.Thinking = a.Variables.Redact(a.partial.Thinking)
	if strings.TrimSpace(a.partial.Thinking) == "" {
		a.partial.Thinking = ""
	}
	if a.partial.Thought == 0 {
		a.partial.Thought = thought
	}
	if a.partial.Content != "" || a.partial.Thinking != "" || a.partial.Call != nil {
		a.Session.Add(a.partial)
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
	saved := a.partial.Call
	a.partial = session.Message{}
	if a.decision != nil && !a.decision.recorded {
		a.Session.Add(a.decision.message())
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
	a.calls = nil
	if cut {
		return tea.Batch(changed, a.resumeCut())
	}
	a.cuts = 0
	if saved != nil {
		a.queueCalls(append([]session.Call{*saved}, calls[1:]...))
	} else if len(calls) > 0 {
		refused = errors.New("its arguments hold a private value that cannot be hidden")
	}
	var acted tea.Cmd
	if refused != nil {
		a.proposal, a.notice = nil, "request rejected: "+refused.Error()
	} else {
		acted = a.act()
	}
	if !a.busy && a.taken() == nil && a.proposal == nil && a.held == nil {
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
	a.proposal = nil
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

// act takes up what a finished reply asks for: its next call, or a compaction that is due.
// a request belongs to the reply that made it, so one that never reached a dialog ends here.
// what the reply leads to is asked once the user's input is free.
func (a *App) act() tea.Cmd {
	a.proposal = nil
	if a.taken() != nil {
		return a.runCall()
	}
	return a.settleContext()
}

// requestCommand takes up a command the assistant asked for: it waits for a compaction that is due, then for
// whoever decides on it.
func (a *App) requestCommand(call *pendingCall) tea.Cmd {
	a.passCall()
	request, err := contextual.Command(call.Call)
	if err != nil {
		a.notice = "request rejected: " + err.Error()
		return nil
	}
	a.proposal = &proposal{Command: request.Command, Reason: request.Reason, Title: request.Title, Text: request.Command, Language: "sh", Source: "model", Continue: true, Background: request.Background, Notify: request.Notify}
	return a.settleContext()
}

// settleContext makes or offers a compaction that is due, then offers the command that waits for it.
func (a *App) settleContext() tea.Cmd {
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
