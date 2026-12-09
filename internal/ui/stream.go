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
		// the conversation is taken: the prompt waits its turn and joins the next model call.
		a.queued = append(a.queued, text)
		a.rememberInput(text)
		a.Prompt = vim.New()
		a.notice = "prompt queued · sent with the next model call · press " + a.Config.Keys["cancel"] + " to edit it"
		return nil
	}

	if err := a.refreshVariables(); err != nil {
		a.notice = err.Error()
		return nil
	}

	probe, _, _ := a.pendingEvidence()
	released := a.releaseAwaited(&probe)
	// prompts still queued were written first, so they are sent first, in the same save.
	a.takeQueued(&probe)
	switch {
	case a.proposal != nil && a.proposal.revising:
		probe.Messages = append(probe.Messages, session.Message{Role: "notice", Content: a.revision(*a.proposal)})
	case a.pendingTool != nil && a.call != nil:
		// the call is out or its reply is waiting: what it did is done, and only the reply is lost.
		probe.Messages = append(probe.Messages, session.Message{Role: "notice", Content: "the last tool call was made, but its reply was not kept: the user sent a new prompt first."})
	case a.proposal != nil && a.proposal.Continue || a.pendingTool != nil:
		// the prompt takes the place of what the assistant was waiting to do, and the model is told so.
		probe.Messages = append(probe.Messages, session.Message{Role: "notice", Content: "the last request was not run: the user sent a new prompt before deciding on it."})
	}
	probe.Messages = append(probe.Messages, session.Message{Role: "user", Content: text})
	if _, err := a.chatBudget(probe); err != nil {
		a.notice = err.Error()
		var overflow *provider.ContextError
		if !errors.As(err, &overflow) {
			return nil
		}
		a.pendingPrompt = text
		if a.compactMode() == "auto" {
			return a.startCompact()
		}
		a.popup = &menu{Kind: "overflow", Title: "compact before sending?", Items: []item{{"yes · compact and keep this draft", "yes", ""}, {"no · keep draft without sending", "no", ""}}}
		return nil
	}

	probe.Draft = ""
	if probe.Title == "untitled" {
		probe.Title = firstWords(text)
	}
	// nothing of the old turn is given up until the new one is saved.
	if err := a.Store.Save(probe); err != nil {
		a.notice = err.Error()
		return nil
	}
	original := a.Session
	a.Session, a.queued = probe, nil
	a.rememberInput(text)
	a.Prompt = vim.New()
	a.agentReads, a.pendingTool, a.further = 0, nil, nil
	a.agentSteps = 0
	a.generation, a.agentStopped = session.ID(), false
	// a new prompt supersedes whatever the assistant was waiting to ask.
	a.proposal, a.pendingAgent = nil, false
	a.dropHeld()
	for _, id := range released {
		delete(a.awaited, id)
	}
	return a.startChatSubmission(&chatSubmission{Before: original, Draft: draft})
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

	// the prompts stay queued until the context has room, so declining compaction returns them to the draft.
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
		if a.compactMode() == "auto" {
			cmd := a.startCompact()
			if !a.busy {
				a.pause()
			}
			return cmd
		}
		return a.raise("compaction", func() tea.Cmd {
			// the queue may have gone back to the draft while this waited.
			if len(a.queued) == 0 {
				return nil
			}
			a.popup = &menu{Kind: "overflow", Title: "compact before sending the queued prompt?", Items: []item{{"yes · compact and send", "yes", ""}, {"no · return it to the draft", "no", ""}}}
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
		candidate.Messages = append(candidate.Messages, session.Message{Role: "notice", Content: userSpeaks})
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
func (a *App) restoreQueued() {
	// the draft belongs to the conversation on screen; any other keeps its prompts queued for its next call.
	if len(a.queued) == 0 || !a.onScreen() {
		return
	}
	text := strings.Join(a.queued, "\n\n")
	if draft := a.Prompt.String(); draft != "" {
		text += "\n\n" + draft
	}
	a.Prompt.Set(text)
	a.queued = nil
}

// startChat prepares session context and starts a cancellable response stream with corrective retries.
func (a *App) startChat() tea.Cmd {
	return a.startChatSubmission(nil)
}

// startChatSubmission retains the submitted draft until transformed context has passed validation.
func (a *App) startChatSubmission(submission *chatSubmission) tea.Cmd {
	if a.onScreen() && a.loading {
		a.notice = "model is loading"
		if submission == nil {
			// a turn that goes on after the model was changed waits for the new model and continues by itself.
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

	// checked before anything is added to the conversation, so a call that cannot start leaves no trace when retried.
	think, err := a.Info.Think(a.Config.Thinking)
	if err != nil && !a.onScreen() {
		think, err = a.Info.Think("auto")
	}
	if err != nil {
		a.notice = err.Error() + "; /retry after changing /think"
		return nil
	}
	// a call the user did not just submit never snapshots a shell pane they are typing in,
	// and the panes belong to the conversation on screen.
	if a.Config.Execution.AutoShare && a.onScreen() && (submission != nil || !a.shellFocused()) {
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
		if a.compactMode() == "auto" {
			return a.startCompact()
		}
		ask := func() tea.Cmd {
			a.popup = &menu{Kind: "overflow", Title: "compact before continuing?", Items: []item{{"yes", "yes", "archive and compact"}, {"no", "no", "keep context without sending"}}}
			return nil
		}
		if submission != nil {
			// the user's own send is what asks, so the question follows it directly.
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
	return a.next()
}

// receive applies current stream events, persists completed responses and schedules follow-up actions.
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
		a.phase = "responding"
		if m.Chunk.Message.Thinking != "" || m.Chunk.Thinks {
			a.phase = "thinking"
		}
		if m.Chunk.Thinks {
			// the provider says the model thinks; whether it shares the text is seen as the pieces arrive.
			a.partial.Thought, a.thinkingSince = max(a.partial.Thought, 1), time.Now()
		} else if m.Chunk.Message.Content != "" && !a.thinkingSince.IsZero() {
			// the first word ends the thinking: until the provider gives its own count, this one stands.
			a.partial.Thought, a.thinkingSince = max(1, time.Since(a.thinkingSince).Milliseconds()), time.Time{}
		}
		return a.next()
	}

	a.busy = false
	a.cancel = nil
	var overflow *provider.ContextError
	if errors.As(m.Err, &overflow) && a.partial.Content == "" && a.partial.Thinking == "" && m.Chunk.Message.Content == "" && m.Chunk.Message.Thinking == "" {
		return a.recoverTransformedBudget(m)
	}

	if m.Err != nil {
		if m.Chunk.Message.Content != "" || m.Chunk.Message.Thinking != "" {
			a.partial = m.Chunk.Message
		}
		a.partial.Interrupted = true
		// nothing is sent on top of a reply that failed; the user decides with the text back in the draft.
		a.restoreQueued()
		a.notice = m.Err.Error() + " · /retry"
	} else {
		a.partial = m.Chunk.Message
		a.notice = fmt.Sprintf("%.1f tokens/s · %d output tokens", m.Chunk.Usage(0).TokensPerSecond, m.Chunk.EvalCount)
		if m.Chunk.Reason == "length" {
			a.notice += " · output limit reached"
		}
	}

	a.partial.Content = contextual.RedactActions(a.partial.Content, a.Variables.Redact, a.Session.RunIDs())
	a.partial.Thinking = a.Variables.Redact(a.partial.Thinking)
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
	if err := a.Store.Save(a.Session); err != nil {
		a.notice = "save failed: " + err.Error()
		return nil
	}
	// the reply is finished and stored: what the user changed while it was written takes effect before
	// anything the reply leads to, so the next request is made under the new settings.
	changed := a.applyDeferred(false)
	if m.Err != nil {
		return changed
	}
	a.further = nil
	for _, block := range m.Chunk.Further {
		a.further = append(a.further, contextual.RedactActions(block, a.Variables.Redact, a.Session.RunIDs()))
	}
	acted := a.act(m)
	if !a.busy && a.pendingTool == nil && a.proposal == nil && a.call == nil && a.held == nil {
		a.startTitle()
	}
	return tea.Batch(changed, acted)
}

// act takes up what a finished reply asks for: a tool call, a command request, or a compaction that is due.
func (a *App) act(m streamMsg) tea.Cmd {
	// a request belongs to the reply that made it, so one that never reached a dialog ends here.
	a.proposal = nil

	if a.protocol() == "agent" {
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
			if a.agentSteps >= a.Config.Execution.MaxSteps {
				a.overBudget("requested command")
				return nil
			}
			a.proposal = &proposal{Command: request.Command, Reason: request.Reason, Title: request.Title, Text: request.Command, Language: "sh", Source: "model", Continue: true, Background: request.Background}
		}
	}

	// what the reply leads to is asked once the user's input is free; the approval follows the compaction answer.
	switch contextual.Decision(a.compactMode(), a.Session.Declines, a.chatUsed() >= int(float64(a.contextLimit())*a.Config.Compact.Threshold)) {
	case "compact":
		return a.startCompact()
	case "ask":
		return a.raise("compaction", func() tea.Cmd {
			a.popup = &menu{Kind: "compact", Title: fmt.Sprintf("context threshold reached · %d/3 declines", a.Session.Declines), Items: []item{{"yes · archive and compact", "yes", ""}, {"no · ask after the next response", "no", ""}}}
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
