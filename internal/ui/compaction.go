package ui

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/contextual"
	"github.com/erdajt/wraith/internal/store"
)

// startCompact caches and archives the session before starting asynchronous compaction.
func (a *App) startCompact() tea.Cmd {
	if a.onScreen() && a.loading {
		a.notice = "wait for model loading before compacting"
		return nil
	}
	if a.busy {
		a.notice = "an operation is already running"
		return nil
	}
	if a.demo {
		a.notice = "compaction is disabled in demo mode"
		return nil
	}
	if err := a.refreshVariables(); err != nil {
		a.notice = err.Error()
		return nil
	}

	s := a.Session.Clone()
	c := a.runtimeConfig()
	c.Model = s.Model
	instructions := a.Instructions
	client, owner := a.Client, a.conversation
	think, thinkingErr := a.Info.Think("off")
	if thinkingErr != nil {
		think, _ = a.Info.Think("low")
	}

	if err := (store.Store{Root: filepath.Join(a.Paths.Cache, "compaction")}).Save(s); err != nil {
		a.notice = "could not save recovery cache: " + err.Error()
		return nil
	}
	archive, err := a.Store.Archive(s)
	if err != nil {
		a.notice = "could not archive context: " + err.Error()
		return nil
	}

	timeout, _ := time.ParseDuration(c.Timeout)
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	a.cancel = cancel
	a.busy = true
	a.compacting = true
	a.phase = "archiving context"
	go func() {
		defer cancel()

		result, e := contextual.Compact(ctx, client, s, c, instructions, think, func(phase string) { a.post(progressMsg{owner, phase}) })
		a.post(compactMsg{owner, result, archive, e})
	}()
	return a.next()
}

// compactMode is always auto beside the screen, where nobody can be asked.
func (a *App) compactMode() string {
	if !a.onScreen() {
		return "auto"
	}
	return a.Config.Compact.Mode
}

// failUnseen ends a background conversation whose queue would otherwise retry the failed step for ever.
func (a *App) failUnseen() {
	if !a.onScreen() {
		a.pause()
	}
}

// finishCompact saves accepted compacted context and resumes pending work when still applicable.
func (a *App) finishCompact(m compactMsg) tea.Cmd {
	a.busy = false
	a.compacting = false
	a.cancel = nil
	if m.Err != nil {
		a.pendingPrompt = ""
		a.pendingAgent = false
		a.pendingTool, a.agentStopped = nil, true
		a.restoreQueued()
		a.notice = "compaction stopped: " + m.Err.Error()
		a.failUnseen()
		return a.reoffer()
	}

	m.Session.Draft, m.Session.Title, m.Session.Named = a.Session.Draft, a.Session.Title, a.Session.Named
	m.Session.Archives = append(m.Session.Archives, m.Archive)
	if err := a.Store.Save(m.Session); err != nil {
		a.pendingPrompt = ""
		a.pendingAgent = false
		a.pendingTool, a.agentStopped = nil, true
		a.restoreQueued()
		a.notice = "could not commit compacted context: " + err.Error()
		a.failUnseen()
		return a.reoffer()
	}
	if a.onScreen() {
		// the windows and their folds show this conversation, so they follow its messages to their new places.
		a.remapConversation(a.Session.Messages, m.Session.Messages)
		a.thinkingExpanded = map[string]bool{}
	}
	a.Session = m.Session
	a.notice = "compacted · original context archived · pins and prior facts retained"

	if a.pendingPrompt != "" {
		pending := a.pendingPrompt
		a.pendingPrompt = ""
		if strings.TrimSpace(a.Prompt.String()) == pending {
			return a.submit()
		}
		a.notice += " · draft changed during compaction; review before sending"
	}

	if a.pendingTool != nil {
		return a.runPendingTool()
	}
	if a.pendingAgent {
		// the call compaction made room for is owed like any other, so it survives a start that fails.
		a.pendingAgent = false
		return a.continueEvidence()
	}

	if a.proposal != nil {
		return a.offer()
	}
	return nil
}

// declineOverflow keeps the context as it is: nothing pending is sent, and queued prompts return to the draft.
func (a *App) declineOverflow() {
	a.pendingPrompt = ""
	a.pendingAgent = false
	if a.call != nil && a.call.result != nil {
		// the call was made: the assistant is told its reply is gone, not left to think nothing happened.
		a.toolNotice("the last tool call was made, but its reply was not kept: the conversation had no room for it.")
		a.cancelCall()
	}
	a.pendingTool = nil
	a.restoreQueued()
}

// declineCompact persists a decline and starts compaction after the third refusal.
func (a *App) declineCompact() tea.Cmd {
	a.popup = nil
	a.Session.Declines++
	a.persist(fmt.Sprintf("compaction declined %d/3", a.Session.Declines))

	if a.Session.Declines >= 3 {
		return a.startCompact()
	}
	if a.proposal != nil {
		// the key that answered this question may be followed by another: the approval waits for quiet like any other.
		return a.offer()
	}
	return nil
}
