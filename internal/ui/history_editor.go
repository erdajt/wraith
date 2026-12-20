package ui

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/diff"
	"github.com/erdajt/wraith/internal/fsutil"
	"github.com/erdajt/wraith/internal/session"
)

// receiveCapturedEdit retains one accepted file edit until its durable operation can start.
func (a *App) receiveCapturedEdit(message editedMsg, maxBytes, maxRecords int) tea.Cmd {
	if message.Kind != "change" && message.Kind != "file" {
		return a.receiveEdit(message)
	}
	if a.pendingFileEdit != nil {
		return nil
	}
	completion, cmd := a.takeEdit(message)
	if completion == nil {
		return cmd
	}

	var operation *historyOperation
	a.within(completion.origin.owner, func() tea.Cmd {
		change := message.Change
		if completion.err != nil || change == nil || change.settled || change.committing || len(completion.text) > changeLimit || a.Session.ID != message.SessionID {
			return nil
		}
		kind := "editor"
		if message.Kind == "change" {
			if a.call != message.Call || a.offered() != change || strings.TrimSuffix(completion.text, "\n") == strings.TrimSuffix(change.Content, "\n") {
				return nil
			}
			kind = "host"
		}
		if change.before.State.Exists && completion.text == string(change.before.Data) {
			return nil
		}

		change.Content = completion.text
		work := &fileCaptureWork{editor: completion, change: *change, request: captureRequest{writer: a.Session.ID, generation: a.generation, action: session.ID(), kind: kind}, maxBytes: maxBytes, maxRecords: maxRecords}
		if work.request.generation == "" {
			work.request.generation = session.ID()
		}
		if kind == "host" {
			change.edited = true
			change.unified, change.added, change.removed = diff.Unified(string(change.before.Data), change.Content, 3)
			work.reply, work.source = *a.call.result, a.call.result
		}
		change.committing = true
		operation = a.newHistoryOperation()
		operation.file = work
		return nil
	})
	if operation == nil {
		return a.finishEditorCompletion(completion)
	}

	a.pendingFileEdit, a.editing = operation, false
	a.unlend()
	completion.origin.capture(a)
	a.editorOrigin = completion.origin
	return a.startPendingFileEdit()
}

// startPendingFileEdit transfers the original receipt, never rereading its editor file.
func (a *App) startPendingFileEdit() tea.Cmd {
	operation := a.pendingFileEdit
	if operation == nil || a.historyWork != nil {
		return nil
	}
	a.pendingFileEdit = nil
	if !a.capturedChangeCurrent(operation) {
		operation.file.revoked = true
		operation.file.mutation.err = context.Canceled
		return a.publishCapturedChange(operation)
	}
	a.historyWork = operation
	return a.dispatchCapturedChange(operation, "prepare", nil)
}

// publishCapturedEditor reports an original historical edit without waking a model.
func (a *App) publishCapturedEditor(operation *historyOperation) tea.Cmd {
	work := operation.file
	if work.mutation.written {
		a.changed = slices.DeleteFunc(a.changed, func(k kept) bool { return k.path == work.change.target })
	}
	if work.mutation.err != nil {
		a.notice = work.mutation.err.Error()
		return nil
	}
	a.unanswered("the user edited a previously changed file in their editor; read the files you intend to change before changing them again.", "you edited a previously changed file", "saved "+a.pathShown(work.change.target))
	return nil
}

// settleCapturedEditor cleans only accepted bytes and releases the original deferred callers once.
func (a *App) settleCapturedEditor(operation *historyOperation, cmd tea.Cmd, continueEditor bool) tea.Cmd {
	work := operation.file
	completion := work.editor
	applied := work.mutation.written && work.mutation.err == nil
	retained := true
	if applied {
		data, err := fsutil.ReadLimit(completion.message.File.Path, changeLimit)
		if err == nil && string(data) == completion.text {
			completion.message.File.Remove()
			retained = false
		} else if errors.Is(err, os.ErrNotExist) {
			retained = false
		}
	}
	if retained {
		operation.owner.notice += " · edit retained at " + completion.message.File.Path
	}

	if a.editorOrigin == completion.origin {
		a.editorOrigin = nil
	}
	pending := completion.pending
	completion.pending = nil
	return a.resumeEdit(completion.message, pending, cmd, applied && continueEditor, completion.origin)
}
