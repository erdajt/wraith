package ui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

// recoverTransformedBudget restores an untouched submitted draft before offering compaction.
func (a *App) recoverTransformedBudget(m streamMsg) tea.Cmd {
	a.notice = m.Err.Error()
	a.pendingAgent = true
	restored := false
	if m.Submission != nil && m.Submission.Before.ID == a.Session.ID && a.Prompt.String() == "" {
		candidate := m.Submission.Before
		candidate.Draft = m.Submission.Draft
		if err := a.Store.Save(candidate); err != nil {
			a.notice += " · draft remains in conversation; restore failed: " + err.Error()
			return nil
		}
		a.Session = candidate
		a.Prompt.Set(m.Submission.Draft)
		// prompts queued behind the one that came back follow it, in the order they were written.
		if len(a.queued) > 0 {
			a.Prompt.Set(strings.Join(append([]string{m.Submission.Draft}, a.queued...), "\n\n"))
			a.queued = nil
		}
		a.pendingPrompt = strings.TrimSpace(a.Prompt.String())
		a.pendingAgent = false
		restored = true
	}
	if a.Config.Compact.Mode == "auto" {
		return a.startCompact()
	}
	ask := func() tea.Cmd {
		a.popup = &menu{Kind: "overflow", Title: "transformed request exceeds context · compact?", Items: []item{
			{"yes · compact and retry", "yes", "preserve the prompt"},
			{"no · keep without sending", "no", "change the hook or context limit"},
		}}
		return nil
	}
	if restored {
		// the draft in the prompt is the one this very question is about, so it does not hold the question back.
		return ask()
	}
	return a.raise("compaction", ask)
}
