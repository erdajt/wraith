package ui

import (
	"cmp"
	"context"
	"errors"
	"os"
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

	cmd = a.within(completion.origin.owner, func() tea.Cmd {
		change := message.Change
		if completion.err != nil || change == nil || change.settled || change.committing || len(completion.text) > changeLimit || a.Session.ID != message.SessionID {
			return nil
		}
		if change.before.State.Exists && completion.text == string(change.before.Data) {
			return nil
		}
		if message.Kind == "change" {
			if a.made() != message.Call || a.offered() != change || change.settle == nil || strings.TrimSuffix(completion.text, "\n") == strings.TrimSuffix(change.Content, "\n") {
				return nil
			}
			change.Content, change.edited, change.editor = completion.text, true, completion
			change.unified, change.added, change.removed = diff.Unified(string(change.before.Data), change.Content, 3)
			return change.settle(*a.made().result, decision{Verdict: "allow"})
		}

		change.Content, change.committing = completion.text, true
		operation := a.newHistoryOperation()
		operation.file = &fileCaptureWork{editor: completion, change: *change, request: captureRequest{writer: a.Session.ID, generation: cmp.Or(a.generation, session.ID()), action: session.ID(), kind: "editor", group: a.captureGroup(operation.root)}, maxBytes: maxBytes, maxRecords: maxRecords}
		a.pendingFileEdit = operation
		return nil
	})
	if a.pendingFileEdit == nil {
		return tea.Batch(cmd, a.finishEditorCompletion(completion))
	}

	a.editing = false
	a.unlend()
	completion.origin.capture(a)
	a.editorOrigin = completion.origin
	return tea.Batch(cmd, a.startPendingFileEdit())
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
	if work.mutation.err != nil {
		a.notice = work.mutation.err.Error()
		return nil
	}
	a.news("the user edited a previously changed file in their editor; read the files you intend to change before changing them again.", "you edited a previously changed file", "saved "+a.pathShown(work.change.target))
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
