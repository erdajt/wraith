package ui

import (
	"cmp"
	"slices"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/editor"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/session"
)

// packageDialog is what a package asks the user inside a call. it lives as long as the invocation it was made in and is
// answered once: until its callback has run, its dialog stays without taking keys. rows is its body as wrapped for
// paper.
type packageDialog struct {
	runtime  *plugin.Runtime
	spec     plugin.Dialog
	answered bool
	rows     []string
	paper    paper
}

// asksFor returns the package's side of a question, held or open.
func (q *question) asksFor() *packageDialog {
	if q == nil {
		return nil
	}
	return q.dialog
}

// asking returns the package's side of the dialog on top of the conversation.
func (c *conversation) asking() *packageDialog {
	if c.popup == nil {
		return nil
	}
	return c.popup.Asks.asksFor()
}

// askedIn finds the conversation whose call a package is deciding on, preparing or answering in an invocation.
func (a *App) askedIn(invocation string) *conversation {
	for _, c := range a.conversations() {
		if call := c.taken(); invocation != "" && call != nil && (call.gating.invocation == invocation || c.made() != nil && c.made().invocation == invocation) {
			return c
		}
	}
	return nil
}

// askInCall makes the dialog of a package a question of the conversation. one that follows from an answer takes the
// place of the dialog before it, so that nothing else gets in between.
func (a *App) askInCall(runtime *plugin.Runtime, spec plugin.Dialog) tea.Cmd {
	refuse := func(reason string) tea.Cmd {
		return a.submitPluginDecision(pluginDecisionMsg{runtime: runtime, dialog: spec, data: map[string]any{"cancelled": true, "reason": reason}})
	}
	if spec.OfChange() && a.taken().prepared.change == nil {
		return refuse("the call changes no file")
	} else if spec.EditsChange() && a.made() != nil {
		return refuse("the change is already allowed as it is")
	}
	before := a.asking()
	follows := before != nil && before.answered && before.spec.Invocation == spec.Invocation
	if a.held != nil || a.popup != nil && a.popup.Asks != nil && !follows {
		return refuse("busy")
	}

	q := a.packageQuestion(&packageDialog{runtime: runtime, spec: spec})
	switch {
	case follows:
		a.wary = false
		return q.open()
	case q.row != "":
		return a.wait(q)
	}
	return a.raise(q)
}

// packageQuestion asks what a package wants to know. leaving the dialog is an answer too: the package decides what it
// means for the call.
func (a *App) packageQuestion(d *packageDialog) *question {
	answerWith := func(data map[string]any, file *editor.File) tea.Cmd {
		d.answered = true
		return a.within(a.shown, func() tea.Cmd {
			return a.submitPluginDecision(pluginDecisionMsg{runtime: d.runtime, dialog: d.spec, data: data, answers: d, file: file})
		})
	}
	answer := func(data map[string]any) tea.Cmd { return answerWith(data, nil) }
	q := &question{
		owner: "package", label: cmp.Or(d.spec.Label, d.spec.Title), safe: d.spec.Safe, dialog: d, whole: true,
		decline: func() tea.Cmd { return answer(map[string]any{"cancelled": true}) },
		answer: func(m *menu, choice string) tea.Cmd {
			if m.Input != nil {
				return answer(map[string]any{"value": choice})
			}
			index := slices.IndexFunc(d.spec.Items, func(i plugin.DialogItem) bool { return i.ID == choice })
			chosen := map[string]any{"value": d.spec.Items[index].Label, "item_id": choice, "index": index + 1}
			call := a.taken()
			if text := d.spec.Items[index].Edit; text != nil && text.Change {
				change := *call.prepared.change
				edit := a.editFromDialog(d, plugin.EditText{Text: change.Content}, func(edited editedText) tea.Cmd {
					call.gating.text = &savedText{change.target, change.before.State, call.Arguments, edited.text}
					chosen["edited"] = true
					return answerWith(chosen, edited.file)
				})
				edit.change = &change
				return a.within(a.shown, func() tea.Cmd { return a.editForPackage(edit) })
			} else if text != nil {
				return a.within(a.shown, func() tea.Cmd {
					return a.editForPackage(a.editFromDialog(d, text.EditText, func(edited editedText) tea.Cmd {
						chosen["text"] = edited.text
						return answerWith(chosen, edited.file)
					}))
				})
			}
			if view := d.spec.Items[index].View; view != nil && view.Change {
				c := call.prepared.change
				a.showDiff(view.Title+" · :q returns to the choices", string(c.before.Data), c.Content)
				return nil
			} else if view != nil {
				a.showPreview("question-preview", view.Title+" · :q returns to the choices", view.Text)
				return nil
			}
			return answer(chosen)
		},
	}
	if d.spec.Row != "" {
		q.row = session.Brief(d.spec.Row, "", "")
	}
	q.open = func() tea.Cmd {
		m := &menu{Kind: "question", Title: a.asker(d.spec.Title), Asks: q}
		if d.spec.Kind == "input" {
			m.Input = newReader(d.spec.Initial).Buffer
			m.Input.Mode, m.Input.Pos = "insert", len(m.Input.Text)
		}
		for _, choice := range d.spec.Items {
			m.Items = append(m.Items, item{choice.Label, choice.ID, choice.Detail})
		}
		a.popup, a.keyPending = m, nil
		a.cautious()
		return nil
	}
	return q
}

// questionKey edits the text a package asked for. enter gives it to the package and esc from normal mode leaves.
func (a *App) questionKey(k tea.KeyMsg) tea.Cmd {
	m, key := a.popup, k.String()
	switch {
	case key == "enter" || key == "ctrl+s" || key == a.Config.Keys["send"]:
		return m.Asks.answer(m, m.Input.String())
	case key == "esc" && m.Input.Mode == "normal":
		return m.Asks.decline()
	}
	return a.editInput(m.Input, k)
}

// aside takes an answered dialog off the screen while what its callback asked for is applied, which then finds the
// workspace as the user left it. back returns it for a dialog that follows, unless something else took its place
// or the user typed meanwhile: the next dialog then waits like a first one.
func (a *App) aside(d *packageDialog) (back func()) {
	for _, c := range a.conversations() {
		if c.asking() != d {
			continue
		}
		dialog, lent, typed := c.popup, a.lent, a.lastKey
		c.popup = nil
		a.unlend()
		return func() {
			if c.popup == nil && a.shown.popup == nil && a.lent == nil && a.lastKey.Equal(typed) {
				c.popup, a.lent = dialog, lent
			}
		}
	}
	return func() {}
}

// closeAnswered takes a dialog away once its callback has run, unless the callback put another in its place.
func (a *App) closeAnswered(d *packageDialog) {
	if d == nil {
		return
	}
	for _, c := range a.conversations() {
		if c.asking() == d {
			c.popup = nil
		}
	}
}

// reconcileQuestions takes away what a package asked in an invocation that has ended, open or held, with a preview
// opened from it. however the call went on, its answer is not wanted any more and the callback does not run. the screen
// is given back at once, or the next key would go to a conversation that asks nothing.
func (a *App) reconcileQuestions() {
	for _, c := range a.conversations() {
		over := func(d *packageDialog) bool {
			if d == nil || d.runtime == a.plugins && d.runtime.Surfaces().OwnerValid(d.spec.Owner, d.spec.Lease) && d.runtime.InvocationValid(d.spec.Invocation) {
				return false
			}
			d.runtime.DiscardScheduled([]string{d.spec.ID})
			return true
		}
		if over(c.held.asksFor()) {
			c.held = nil
		}
		if over(c.asking()) {
			c.popup = nil
		}
	}
	a.unlend()
}
