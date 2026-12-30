package ui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/editor"
	"github.com/erdajt/wraith/internal/fsutil"
	"github.com/erdajt/wraith/internal/plugin"
)

// editKind asks for a text of a package in the user's editor.
const editKind = "editor.open"

// maxEdited bounds an edited text as it is encoded for the callback, beside the rest of the workspace.
const maxEdited = 640 << 10

// packageEdit is a text of a package on its way through the user's editor. asks is the dialog of a call it was opened
// from, and change is set when the text is what the call would write. the package gets the text only while wanted
// holds; copied is set for the text of a buffer, of which nothing comes back. done takes the outcome, and the file goes
// when the callback that got the text is through.
type packageEdit struct {
	text    plugin.EditText
	change  *fileChange
	asks    *packageDialog
	copied  bool
	session string
	ctx     context.Context
	wanted  func() bool
	done    func(editedText) tea.Cmd
	file    *editor.File
}

type editedText struct {
	text           string
	saved, changed bool
	file           *editor.File
	err            error
}

// packageEditMsg asks for the editor once everything else its callback asked for is done.
type packageEditMsg struct{ edit *packageEdit }

type packageEditedMsg struct {
	edit   *packageEdit
	exit   error
	resume bool
}

// editForPackage opens the editor for a package as soon as it may take the terminal. a newer one takes the place of one
// that still waits.
func (a *App) editForPackage(edit *packageEdit) tea.Cmd {
	var dropped tea.Cmd
	if before := a.packageEdit; before != nil {
		dropped = before.end(editedText{err: queryFailure{"cancelled", "a newer text took its place"}})
	}
	edit.session = a.shown.Session.ID
	a.packageEdit = edit
	opened := a.openPackageEdit()
	if a.packageEdit == edit {
		a.notice = "the editor · opens when what is open is closed"
		if a.shown.busy || a.shown.admission != nil {
			a.notice = "the editor · opens when this response is finished"
		}
	}
	return tea.Batch(dropped, opened)
}

// end gives a package what came of its text, unless nobody waits for it any more.
func (e *packageEdit) end(result editedText) tea.Cmd {
	if !e.wanted() {
		return nil
	}
	return e.done(result)
}

// openPackageEdit opens the editor that waits. it takes the terminal, so it waits for a reply being written, which
// could not be read behind it, and for whatever asks the user something else.
func (a *App) openPackageEdit() tea.Cmd {
	edit := a.packageEdit
	if edit == nil || a.editing {
		return nil
	}
	if !edit.wanted() {
		a.packageEdit = nil
		return nil
	}
	if edit.ctx.Err() != nil || a.shown.Session.ID != edit.session {
		a.packageEdit = nil
		return edit.end(editedText{err: queryFailure{"cancelled", "the conversation on screen changed"}})
	}
	dialog := a.shown.popup
	if a.lent != nil {
		dialog = a.lent.popup
	}
	asked := dialog != nil && dialog.Asks.asksFor() == edit.asks && edit.asks != nil
	if a.shown.busy || a.shown.admission != nil && !a.shown.admission.failed || a.shown.inspection != nil || a.pluginDialog != nil || a.commandMode || dialog != nil && !asked {
		return nil
	}

	a.packageEdit = nil
	extension := editor.Extension(edit.text.Language)
	if edit.change != nil {
		extension = filepath.Ext(edit.change.target)
	}
	file, err := editor.Prepare(filepath.Join(a.Paths.Cache, "edits"), extension, edit.text.Text)
	if err != nil {
		return edit.end(editedText{err: queryFailure{"failed", err.Error()}})
	}
	command, err := file.Command(a.Config.Editor)
	if err != nil {
		file.Remove()
		return edit.end(editedText{err: queryFailure{"failed", err.Error()}})
	}
	edit.file = file
	a.editing, a.editorFile = true, file
	if a.editorOrigin != nil {
		a.editorOrigin.invalid = true
	}
	return tea.ExecProcess(command, func(err error) tea.Msg { return packageEditedMsg{edit: edit, exit: err} })
}

// receivePackageEdit hands an edited text over. keys that waited behind the editor go first: they are older than the
// edit.
func (a *App) receivePackageEdit(m packageEditedMsg) tea.Cmd {
	if !m.resume {
		if !a.editing || a.editorFile != m.edit.file {
			return nil
		}
		a.editing, a.editorFile, a.picturesSent = false, nil, nil
		var cmds []tea.Cmd
		for _, message := range a.editorDeferred {
			cmds = append(cmds, func() tea.Msg { return message })
		}
		a.editorDeferred = nil
		m.resume = true
		return tea.Sequence(append(cmds, func() tea.Msg { return m })...)
	}

	if m.edit.copied {
		m.edit.file.Remove()
		result := editedText{}
		if m.exit != nil {
			result.err = queryFailure{"failed", m.exit.Error()}
		}
		return m.edit.end(result)
	}

	result := editedText{file: m.edit.file}
	result.text, result.saved, result.err = m.edit.file.Result(m.exit)
	if result.err != nil {
		result.err = editFailure(result.err)
	} else if m.edit.change != nil {
		if len(result.text) > changeLimit {
			result.err = queryFailure{"too_large", fmt.Sprintf("the new text is larger than %d kib", changeLimit>>10)}
		}
	} else if err := (plugin.EditText{Text: result.text}).Validate(); err != nil {
		result.err = editFailure(err)
	} else if encoded, _ := json.Marshal(result.text); len(encoded) > maxEdited {
		result.err = queryFailure{"too_large", "the edited text does not fit a callback"}
	}
	if !m.edit.wanted() || m.edit.ctx.Err() != nil {
		result.err = queryFailure{"cancelled", "the extension no longer waits for the edit"}
	}
	before := m.edit.text.Text
	if m.edit.change != nil {
		result.changed = strings.TrimSuffix(result.text, "\n") != strings.TrimSuffix(before, "\n")
	} else {
		if !strings.HasSuffix(before, "\n") {
			result.text = strings.TrimSuffix(result.text, "\n")
		}
		result.changed = result.saved && result.text != before
	}
	if result.err != nil {
		a.keepEdit(result.file, result.err.Error())
	}
	return m.edit.end(result)
}

// editFailure tells an edit that is too large from one that cannot be read.
func editFailure(err error) error {
	if errors.Is(err, fsutil.ErrTooLarge) || errors.Is(err, plugin.ErrEditTooLarge) {
		return queryFailure{"too_large", err.Error()}
	}
	return queryFailure{"failed", err.Error()}
}

// startEdit opens the editor for a package outside a call. inside one the user edits from the dialog that asks, so that
// a decision is not left without one.
func (a *App) startEdit(state *workspaceQueryState) tea.Cmd {
	answer := func(result editedText) tea.Cmd {
		outcome := map[string]any{}
		if state.query.Options.Buffer == "" {
			outcome = map[string]any{"text": result.text, "saved": result.saved, "changed": result.changed}
		}
		message := workspaceQueryMsg{state: state, data: workspaceQueryResult(state.query, outcome, result.err)}
		if result.err == nil {
			message.file = result.file
		}
		return a.deliverWorkspaceQuery(message)
	}
	if state.query.Invocation != "" {
		return answer(editedText{err: queryFailure{"refused", "inside a call an item of a dialog opens the editor"}})
	}
	text, copied := state.query.Options.EditText, state.query.Options.Buffer != ""
	if copied {
		buffer, known := a.surfaceBuffers[state.query.Options.Buffer]
		if !known {
			return answer(editedText{err: missing("that buffer is gone")})
		}
		var err error
		if text.Text, err = a.wholeText(buffer); err != nil {
			return answer(editedText{err: queryFailure{"failed", err.Error()}})
		}
	}
	edit := &packageEdit{
		text: text, copied: copied, ctx: state.context, done: answer,
		wanted: func() bool {
			return a.pluginQueries[state.query.ID] == state && state.runtime == a.plugins && workspaceQueryLive(state.runtime, state.query)
		},
	}
	return func() tea.Msg { return packageEditMsg{edit} }
}

// editFromDialog opens a text a package offers in the dialog of a call. the dialog stays, answerable, unless the user
// changed the text.
func (a *App) editFromDialog(d *packageDialog, text plugin.EditText, answer func(editedText) tea.Cmd) *packageEdit {
	return &packageEdit{
		text: text, ctx: context.Background(), asks: d,
		wanted: func() bool {
			return !d.answered && slices.ContainsFunc(a.conversations(), func(c *conversation) bool { return c.asking() == d })
		},
		done: func(result editedText) tea.Cmd {
			switch {
			case result.changed && result.err == nil:
				return answer(result)
			case result.err == nil:
				result.file.Remove()
				a.notice = "nothing was changed"
			case result.file == nil:
				a.notice = "editor: " + result.err.Error()
			}
			return nil
		},
	}
}

// keepEdit tells where an edit is that no package took. that stays on screen until the next key, before whatever a turn
// that goes on says next.
func (a *App) keepEdit(file *editor.File, why string) {
	a.retained = "edit retained at " + file.Path
	a.shown.notice = why
}

// tookEdit removes the file of an edit once the callback that got the text is through with all it asked for.
func (m *pluginResultMsg) tookEdit() {
	if m.Edit != nil {
		m.Edit.Remove()
		m.Edit = nil
	}
}

// answeredWithEdit removes the file of an edit when its call has its answer. the call takes nothing else then, so the
// file stays when more is left than a word to the user.
func (m *pluginResultMsg) answeredWithEdit(left []plugin.Effect) {
	drops := func(effect plugin.Effect) bool {
		return effect.Name != "" && effect.Name != "notify" && effect.Name != "status.set" && effect.Name != "status.clear" && effect.Name != "standins.refresh"
	}
	for !slices.ContainsFunc(left, drops) {
		m.tookEdit()
		if m.Parent == nil {
			return
		}
		m, left = m.Parent, m.Parent.Result.Effects
	}
}

// missedEdit keeps the file a chain of callbacks was given when one of them failed or something it asked for was
// dropped, with the notice that said why.
func (a *App) missedEdit(m *pluginResultMsg, before string) {
	failed := m.Result.Err
	for m != nil && m.Edit == nil {
		m = m.Parent
	}
	if m == nil {
		return
	}
	why := "the extension did not take the edit"
	if failed != nil {
		why, _, _ = strings.Cut(failed.Error(), "\n")
	} else if a.notice != before {
		why = a.notice
	}
	a.keepEdit(m.Edit, why)
	m.Edit = nil
}
