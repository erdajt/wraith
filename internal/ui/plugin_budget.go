package ui

import (
	"reflect"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/session"
)

// recoverTransformedBudget restores an untouched submitted draft before offering compaction.
// a restored draft is the one the question is about, so it does not hold the question back.
func (a *App) recoverTransformedBudget(m streamMsg) tea.Cmd {
	a.notice = m.Err.Error()
	a.pendingAgent = true
	restored := false
	submission := m.Submission
	if submission != nil && submission.Session == a.Session.ID && a.onScreen() && a.Prompt.String() == "" &&
		submission.From >= 0 && submission.From <= len(a.Session.Messages) && reflect.DeepEqual(a.Session.Messages, submission.Messages) {
		candidate := a.Session.Clone()
		kept := slices.DeleteFunc(candidate.Messages[submission.From:], func(message session.Message) bool {
			return message.Role == "user" && !message.Notice()
		})
		candidate.Messages = candidate.Messages[:submission.From+len(kept)]
		candidate.Draft = strings.Join(append([]string{submission.Draft}, a.queued...), "\n\n")
		if err := a.Store.Save(candidate); err != nil {
			a.notice += " · draft remains in conversation; restore failed: " + err.Error()
			return nil
		}

		a.Session = candidate
		a.promptClaim = nil
		a.Prompt.Set(candidate.Draft)
		a.queued = nil
		a.queuedSaved = nil
		a.pendingPrompt = strings.TrimSpace(a.Prompt.String())
		a.pendingAgent = false
		restored = true
	}

	if a.compactsUnasked() {
		return a.startCompact()
	}
	ask := func() tea.Cmd {
		a.popup = &menu{Kind: "overflow", Title: "transformed request exceeds context · compact?", Items: compactChoices(
			item{"yes · compact and retry", "yes", "preserve the prompt"},
			item{"no · keep without sending", "no", "change the hook or context limit"},
		)}
		return nil
	}
	if restored {
		return ask()
	}
	return a.raise("compaction", ask)
}
