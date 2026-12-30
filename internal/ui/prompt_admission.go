package ui

import (
	"context"
	"errors"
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
	why      string
	withdraw context.CancelFunc
}

// beginHook takes part before prompts are saved. it prepares, then settles once: with what it adds to them, or with an
// error that keeps the words for another try. its context ends when its answer is no longer waited for.
type beginHook func(ctx context.Context, settle func(beginning, error) tea.Cmd) tea.Cmd

// beginning adds to the conversation about to be saved with its new prompts, and returns what follows that save.
type beginning func(candidate *session.Session) (saved func(), err error)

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

// advancePrompt takes a waiting prompt on: packages and the hook are asked once, then the prompt is saved and sent. an
// answer that cannot be used at once is dropped and asked for again, because what it was made from may change meanwhile.
func (a *App) advancePrompt() tea.Cmd {
	if a.historyWork != nil || !a.promptReady() || a.admission.withdraw != nil {
		return nil
	}
	select {
	case <-a.done:
		return nil
	default:
	}
	if cmd, err := a.freshValues(); errors.Is(err, errValuesAsked) {
		return cmd
	} else if err != nil {
		return a.keepPrompt(err.Error(), "/retry or cancel to edit")
	}
	if cmd, ready := a.askRequests(false); !ready {
		return cmd
	}
	if a.begin == nil {
		return a.admitPrompt(nil)
	}

	intent, owner := a.admission, a.conversation
	ctx, cancel := context.WithCancel(context.Background())
	intent.withdraw = cancel
	return a.begin(ctx, func(add beginning, err error) tea.Cmd {
		if ctx.Err() != nil {
			return nil
		}
		cancel()
		intent.withdraw = nil
		return a.within(owner, func() tea.Cmd {
			if err != nil {
				return a.keepPrompt("prompt preparation failed: "+err.Error(), "/retry or cancel to edit")
			}
			if !a.promptReady() {
				return nil
			}
			return a.admitPrompt(add)
		})
	})
}

// keepPrompt leaves a prompt that could not be sent waiting for another try.
func (a *App) keepPrompt(why, how string) tea.Cmd {
	a.dropNotes()
	a.admission.failed, a.admission.why = true, why
	a.notice = why + " · " + how
	return nil
}

// cancelAdmission takes a waiting prompt back. a hook that still prepares for it is not listened to any more.
func (a *App) cancelAdmission() {
	a.dropNotes()
	intent := a.admission
	if intent == nil {
		return
	}
	if intent.withdraw != nil {
		intent.withdraw()
	}
	if intent.directAt >= 0 && intent.directAt < len(a.queued) {
		a.queued[intent.directAt] = intent.rawDraft
	}
	a.admission = nil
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
	a.addNotes(&candidate, first)
	return candidate, released
}

// admitPrompt saves the waiting prompts with what the hook adds to them, then starts or continues the turn.
func (a *App) admitPrompt(add beginning) tea.Cmd {
	intent := a.admission
	if err := a.refreshVariables(); err != nil {
		return a.keepPrompt(err.Error(), "/retry or cancel to edit")
	}
	candidate, released := a.promptCandidate(intent.directAt, "")
	if _, err := a.chatBudget(candidate); err != nil {
		return a.keepPrompt(err.Error(), "/retry after adjusting context, or cancel to edit")
	}

	if a.queuedSaved != nil && candidate.Draft == *a.queuedSaved || intent.directAt >= 0 && candidate.Parent == "" {
		candidate.Draft = ""
	}
	if a.onScreen() && (candidate.Parent == "" || candidate.Draft == "") {
		if claim := a.claimedPrompt(); claim == nil || claim.owner == a.conversation {
			candidate.Draft = a.Prompt.String()
		}
	}
	var saved func()
	if add != nil {
		var err error
		if saved, err = add(&candidate); err != nil {
			return a.keepPrompt(err.Error(), "/retry or cancel to edit")
		}
	}
	if err := a.Store.Save(candidate); err != nil {
		return a.keepPrompt("conversation save failed: "+err.Error(), "/retry or cancel to edit")
	}

	var submission *chatSubmission
	if intent.directAt >= 0 {
		words := slices.Clone(a.queued)
		words[intent.directAt] = intent.rawDraft
		submission = &chatSubmission{Session: candidate.ID, From: len(a.Session.Messages), Messages: candidate.Clone().Messages, Draft: strings.Join(words, "\n\n")}
	}
	a.Session, a.admission, a.queued, a.queuedSaved, a.notes.notices = candidate, nil, nil, nil, nil
	if intent.notice != "" && a.notice == intent.notice {
		a.notice = ""
	}
	if a.told < 0 {
		a.told = len(candidate.Messages)
	}
	a.toolCalls, a.refused, a.owedAfter = 0, 0, time.Time{}
	for _, id := range released {
		delete(a.awaited, id)
	}
	a.forgetDelivered()
	if intent.newTurn {
		a.proposal = nil
		a.generation, a.agentStopped = session.ID(), false
	}
	if saved != nil {
		saved()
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
