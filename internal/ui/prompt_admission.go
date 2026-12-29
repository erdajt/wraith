package ui

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/session"
)

type promptAdmission struct {
	session  string
	directAt int
	rawDraft string
	notice   string
	newTurn  bool
	failed   bool
}

type promptHistoryMsg struct {
	read      *historyOperation
	boundary  uint64
	required  bool
	root      *session.Session
	source    os.FileInfo
	available historyAvailability
	err       error
}

// promptReady permits preparation without giving up the request a direct prompt replaces.
func (a *App) promptReady() bool {
	intent := a.admission
	if intent == nil || intent.failed || intent.session != a.Session.ID || len(a.queued) == 0 || a.queuedDraft || a.busy || a.unsavedDecision() {
		return false
	}
	if a.onScreen() && (a.loading || a.editing || a.visualMode != "") {
		return false
	}
	return intent.directAt >= 0 || a.appendReady() && a.held == nil && !a.paused()
}

// readPromptHistory keeps at most one private history allocated while input remains usable.
func (a *App) readPromptHistory() tea.Cmd {
	if a.historyWork != nil || !a.promptReady() {
		return nil
	}
	select {
	case <-a.done:
		return nil
	default:
	}
	ctx, cancel := context.WithCancel(context.Background())
	phase := &historyPhase{cancel: cancel, result: make(chan historyResult, 1)}
	request := a.newHistoryOperation()
	request.intent, request.phase = a.admission, phase
	a.prepareHistoryReadiness(request)
	a.historyWork = request
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		phase.result <- historyResult{prompt: readPromptRoot(ctx, request)}
		a.post(historyReadyMsg{operation: request, phase: phase})
	}()
	return a.next()
}

// cancelAdmission revokes publication without releasing a reader that still owns its allocation.
func (a *App) cancelAdmission() {
	if read := a.historyWork; read != nil && read.intent != nil && read.owner == a.conversation && read.intent == a.admission && read.phase != nil {
		read.phase.cancel()
	}
	if intent := a.admission; intent != nil && intent.directAt >= 0 && intent.directAt < len(a.queued) {
		a.queued[intent.directAt] = intent.rawDraft
	}
	a.admission = nil
}

// finishPromptHistory rechecks the live owner before rebuilding and saving its current prompt batch.
func (a *App) finishPromptHistory(m promptHistoryMsg) tea.Cmd {
	if a.historyWork != m.read {
		return nil
	}
	if !a.retireHistory(m.read) {
		return nil
	}
	select {
	case <-a.done:
		return nil
	default:
	}
	owner := m.read.owner
	root := owner.Session.Parent
	if root == "" {
		root = owner.Session.ID
	}
	var cmd tea.Cmd
	if slices.Contains(a.conversations(), owner) && owner.admission == m.read.intent && owner.Session.ID == m.read.intent.session && root == m.read.root {
		cmd = a.within(owner, func() tea.Cmd {
			if !a.readinessCurrent(m.read.readiness) {
				m.err = errors.New("conversation history references changed during prompt preparation")
			} else {
				a.readiness.known, a.readiness.failed = true, m.err != nil
				a.readiness.available = m.available
			}
			if m.err != nil {
				a.admission.failed = true
				a.notice = "prompt preparation failed: " + m.err.Error() + " · /retry or cancel to edit"
				return nil
			}
			if !a.promptReady() {
				return nil
			}
			return a.admitPrompt(m)
		})
	}
	return tea.Batch(cmd, a.advanceHistory())
}

// promptCandidate orders current evidence, queued words and the request withdrawn by a direct prompt.
func (a *App) promptCandidate(directAt int, extra string) (session.Session, []string) {
	candidate, _, _ := a.undelivered()
	released := a.releaseAwaited(&candidate)
	a.takeQueued(&candidate)
	first := len(candidate.Messages) - len(a.queued)
	if extra != "" {
		candidate.Add(session.Message{Role: "user", Content: extra})
		if candidate.Title == "untitled" {
			candidate.Title = firstWords(extra)
		}
	}
	if directAt >= 0 {
		if notice, ok := a.promptWithdrawal(); ok {
			after := slices.Clone(candidate.Messages[first+directAt:])
			candidate.Messages = candidate.Messages[:first+directAt]
			if a.proposal != nil && !a.proposal.Continue {
				candidate.Share(notice)
			} else {
				candidate.Add(notice)
			}
			candidate.Messages = append(candidate.Messages, after...)
		}
	}
	return candidate, released
}

// admitPrompt publishes checkpoints only with a successful save of the accepted words.
func (a *App) admitPrompt(m promptHistoryMsg) tea.Cmd {
	intent := a.admission
	if err := a.refreshVariables(); err != nil {
		intent.failed = true
		a.notice = err.Error() + " · /retry or cancel to edit"
		return nil
	}
	candidate, released := a.promptCandidate(intent.directAt, "")
	if _, err := a.chatBudget(candidate); err != nil {
		intent.failed = true
		a.notice = err.Error() + " · /retry after adjusting context, or cancel to edit"
		return nil
	}

	unavailable := ""
	if m.available.restore || m.available.unresolved {
		unavailable = "file-recovery-required"
	} else if a.fileWritersActive() {
		unavailable = "file-writers-active"
	}
	for i := len(a.Session.Messages); i < len(candidate.Messages); i++ {
		message := &candidate.Messages[i]
		if message.Role == "user" && !message.Notice() {
			message.Checkpoint = &session.FileCheckpoint{ID: session.ID(), Root: m.read.root, Boundary: m.boundary, Unavailable: unavailable}
		}
	}
	if a.queuedSaved != nil && candidate.Draft == *a.queuedSaved || intent.directAt >= 0 && candidate.Parent == "" {
		candidate.Draft = ""
	}
	if a.onScreen() && (candidate.Parent == "" || candidate.Draft == "") {
		if claim := a.claimedPrompt(); claim == nil || claim.owner == a.conversation {
			candidate.Draft = a.Prompt.String()
		}
	}
	if err := a.referencePromptRoot(m); err != nil {
		intent.failed = true
		a.notice = "file history preparation failed: " + err.Error() + " · /retry or cancel to edit"
		return nil
	}
	candidate.FileHistory = m.read.root
	if err := a.Store.Save(candidate); err != nil {
		intent.failed = true
		a.notice = "conversation save failed: " + err.Error() + " · /retry or cancel to edit"
		return nil
	}

	var submission *chatSubmission
	if intent.directAt >= 0 {
		words := slices.Clone(a.queued)
		words[intent.directAt] = intent.rawDraft
		submission = &chatSubmission{Session: candidate.ID, From: len(a.Session.Messages), Messages: candidate.Clone().Messages, Draft: strings.Join(words, "\n\n")}
	}
	a.Session, a.admission, a.queued, a.queuedSaved = candidate, nil, nil, nil
	if a.readiness == m.read.readiness {
		a.readiness.reference, a.readiness.required = candidate.FileHistory, true
	}
	if intent.notice != "" && a.notice == intent.notice {
		a.notice = ""
	}
	if a.notice == "" {
		a.notice = a.historyReadinessNotice()
	}
	if a.notice == "" && m.available.restore {
		a.notice = "a file restoration is unfinished · settle it with /file-recovery"
	}
	if a.told < 0 {
		a.told = len(candidate.Messages)
	}
	a.toolCalls, a.owedAfter = 0, time.Time{}
	for _, id := range released {
		delete(a.awaited, id)
	}
	a.forgetDelivered()
	if intent.newTurn {
		a.proposal = nil
		a.generation, a.agentStopped = session.ID(), false
		a.captureRoot, a.captureGeneration, a.captureBoundary = m.read.root, a.generation, m.boundary
	}
	if submission != nil {
		a.cuts, a.pendingAgent = 0, false
		a.dropCalls()
		a.dropRequest()
		a.dropHeld()
		return a.startChatSubmission(submission)
	}
	a.dropWaiting("the user sent a new prompt first")
	return a.continueEvidence()
}

// promptWithdrawal explains the unfinished request superseded by direct input.
func (a *App) promptWithdrawal() (session.Message, bool) {
	if a.proposal != nil && a.proposal.revising {
		return a.revision(*a.proposal), true
	}
	return a.unfinished("the user sent a new prompt", "you sent a prompt")
}

// unfinished explains what became of the request that something else ended first. by says to the model what that
// was, and shown says it to the user.
func (a *App) unfinished(by, shown string) (session.Message, bool) {
	text, row := "", ""
	switch {
	case a.wanted() != nil:
		text, row = "the file the last tool call asked to read was not given to you: "+by+" before it was decided on.", "the file was not shared: "+shown+" first"
	case a.changeAuthorized():
		text, row = "the last file change was authorized before "+by+"; its outcome is being saved. inspect the file before changing it again.", "file change outcome is being saved"
	case a.offered() != nil && a.offered().committing:
		text, row = "the change the last tool call asked for was not made: "+by+" before it was written.", "the change was not made: "+shown+" first"
	case a.offered() != nil && !a.offered().settled:
		text, row = "the change the last tool call asked for was not made: "+by+" before it was decided on.", "the change was not made: "+shown+" first"
	case a.offered() != nil && a.offered().uncertain:
		text, row = "the file was replaced, but its final state or durability could not be verified, and the tool reply was not kept: "+by+" first. inspect the file before changing it again.", "the file was replaced · its tool reply was not kept"
	case a.offered() != nil:
		text, row = "the file change was applied, but its tool reply was not kept: "+by+" first. read the file before changing it again.", "the file was changed · its tool reply was not kept"
	case a.made() != nil:
		text, row = "the last tool call was made, but its reply was not kept: "+by+" first.", "the last tool call's reply was not kept: "+shown+" first"
	case a.proposal != nil && a.proposal.Continue || a.taken() != nil:
		text, row = "the last request was not run: "+by+" before it was decided on.", "the last request was not run: "+shown+" first"
	default:
		return session.Message{}, false
	}
	return session.Message{Role: "notice", Content: text, Shown: row}, true
}
