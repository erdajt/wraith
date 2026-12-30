package ui

import (
	"slices"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/plugin"
)

// question is what a conversation asks of the user, which is one thing at a time. owner is the feature that asks
// and label what the status line calls it. row is its line while it waits in the conversation, as in blocks mode.
// open draws its dialog, answer acts on a choice made there and decline is what leaving it says. whole hides
// the rest of the screen behind it. safe is the choice it opens on when nobody asked to see it, "view" when it names
// none, and dialog is set when a package asks.
type question struct {
	owner, label, row string
	safe              string
	open              func() tea.Cmd
	answer            func(m *menu, choice string) tea.Cmd
	decline           func() tea.Cmd
	whole             bool
	dialog            *packageDialog
}

// asks reports whether a dialog, or a preview opened from it, belongs to a question of owner.
func (m *menu) asks(owner string) bool { return m != nil && m.Asks != nil && m.Asks.owner == owner }

// offers reports whether a question can be answered with choice.
func (m *menu) offers(choice string) bool {
	return m.Asks != nil && slices.ContainsFunc(m.Items, func(i item) bool { return i.Value == choice })
}

// closeQuestion takes the question of owner away, held or open. one that another feature asks stays.
func (a *App) closeQuestion(owner string) {
	if a.held != nil && a.held.owner == owner {
		a.held = nil
	}
	if a.popup.asks(owner) {
		a.popup = nil
	}
}

// answerQuestion acts on a choice. the dialog stays under a choice that only looks at the request or edits it, and
// under one a package has yet to hear of.
func (a *App) answerQuestion(m *menu, choice string) tea.Cmd {
	a.popup = nil
	if choice == "view" || choice == "edit" || m.Asks.dialog != nil {
		a.popup = m
	}
	return m.Asks.answer(m, choice)
}

// entered says what enter on the row of a waiting question does at once, or nothing when it opens the question.
func (q *question) entered() string {
	d := q.asksFor()
	if d == nil || d.spec.Enter == "" {
		return ""
	}
	if i := slices.IndexFunc(d.spec.Items, func(i plugin.DialogItem) bool { return i.ID == d.spec.Enter }); i >= 0 && d.spec.Items[i].View != nil {
		return "shows"
	}
	return "edits"
}
