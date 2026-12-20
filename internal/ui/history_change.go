package ui

import (
	"context"
	"errors"
	"reflect"
	"slices"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/session"
)

type fileCaptureWork struct {
	editor               *editorCompletion
	reply                toolReplyMsg
	source               *toolReplyMsg
	change               fileChange
	request              captureRequest
	identity             captureIdentity
	maxBytes, maxRecords int
	revoked, authorized  bool
	mutation             fileMutation
	progress             *captureProgress
}

// startCapturedChange freezes the original permission while reserving its history asynchronously.
func (a *App) startCapturedChange(reply toolReplyMsg, maxBytes, maxRecords int) tea.Cmd {
	a.reconcileCall()
	if a.historyWork != nil || a.admission != nil || a.call == nil || a.call != reply.call || reply.change == nil || !reply.change.prepared || reply.change.settled || reply.change.committing {
		return nil
	}
	select {
	case <-a.done:
		return nil
	default:
	}

	a.call.result = &reply
	work := &fileCaptureWork{reply: reply, source: a.call.result, change: *reply.change, request: captureRequest{writer: a.Session.ID, generation: a.generation, action: session.ID(), kind: "host"}, maxBytes: maxBytes, maxRecords: maxRecords}
	operation := a.fileCaptureOperation(work)
	reply.change.committing = true
	a.historyWork, a.popup = operation, nil
	return a.dispatchCapturedChange(operation, "prepare", nil)
}

// fileCaptureOperation freezes storage and root reference requirements for one writer.
func (a *App) fileCaptureOperation(work *fileCaptureWork) *historyOperation {
	root := a.Session.Parent
	if root == "" {
		root = a.Session.ID
	}
	operation := &historyOperation{owner: a.conversation, root: root, storage: a.Store, file: work, required: a.Session.FileHistory != ""}
	if owner := a.conversationOf(root); owner != nil {
		operation.live = true
		operation.required = operation.required || owner.Session.FileHistory != ""
	}
	return operation
}

// dispatchCapturedChange transfers the sole decoded history to an eager, non-waiting worker.
func (a *App) dispatchCapturedChange(operation *historyOperation, kind string, history *session.FileHistory) tea.Cmd {
	ctx, cancel := context.WithCancel(context.Background())
	phase := &historyPhase{kind: kind, cancel: cancel, result: make(chan historyResult, 1)}
	operation.phase = phase
	work := *operation.file
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		result := historyResult{mutation: work.mutation, progress: work.progress}
		if history == nil {
			loaded, root := loadHistoryRoot(ctx, operation)
			history, result.prompt, result.err = &loaded, root, root.err
		}
		if result.err == nil {
			switch kind {
			case "prepare":
				result.identity, result.err = prepareChangeHistory(ctx, operation, work, history)
				if result.err == nil {
					result.history = history
				}
			case "apply":
				result.mutation, result.progress, result.err = applyCapturedChange(ctx, operation.storage, history, work.identity, work.change)
				if result.err != nil && result.progress == nil {
					result.mutation.err = result.err
					result.progress = &captureProgress{identity: work.identity, outcomes: []captureOutcome{{status: "cancelled"}}}
				}
			case "reconcile":
				result.err = saveCaptureProgress(operation.storage, history, *work.progress)
			}
		}
		phase.result <- result
		a.post(historyReadyMsg{operation: operation, phase: phase})
	}()
	return a.next()
}

// prepareChangeHistory resaves a visible reservation and never reserves again for a revoked action.
func prepareChangeHistory(ctx context.Context, operation *historyOperation, work fileCaptureWork, history *session.FileHistory) (captureIdentity, error) {
	identity := work.identity
	found := slices.ContainsFunc(history.Records, func(record session.FileCapture) bool { return record.Action == work.request.action })
	if found {
		record, err := capturedChangeRecord(*history, identity, work.change)
		if err != nil {
			return identity, err
		}
		if record.Kind != work.request.kind {
			return identity, errors.New("file capture kind changed during preparation")
		}
	} else {
		if work.revoked {
			return captureIdentity{}, nil
		}
		if err := ctx.Err(); err != nil {
			return captureIdentity{}, err
		}
		candidate, reserved, err := prepareCapturedChange(*history, work.change, work.request, work.maxBytes, work.maxRecords)
		if err != nil {
			return captureIdentity{}, err
		}
		if identity.count != 0 && reserved != identity {
			return identity, errors.New("file capture reservation moved during retry")
		}
		*history, identity = candidate, reserved
	}
	return identity, operation.storage.SaveFileHistory(*history)
}

// capturedChangeCurrent permits effects and publication only for the exact original caller.
func (a *App) capturedChangeCurrent(operation *historyOperation) bool {
	work := operation.file
	call := work.reply.call
	if work.revoked || a.Store != operation.storage || !slices.Contains(a.conversations(), operation.owner) {
		return false
	}
	if work.editor != nil {
		a.reconcileEditor()
		if !work.authorized && (a.editorOrigin != work.editor.origin || work.editor.origin.invalid) {
			return false
		}
	}
	current := false
	a.within(operation.owner, func() tea.Cmd {
		root := a.Session.Parent
		if root == "" {
			root = a.Session.ID
		}
		if work.editor != nil && work.editor.message.Kind == "file" {
			current = root == operation.root && a.Session.ID == work.editor.message.SessionID && a.generation == work.editor.generation
			return nil
		}
		if root != operation.root || a.Session.ID != call.session || a.generation != call.generation || a.call != call || call.runtime != a.plugins || a.agentStopped {
			return nil
		}
		if call.result != work.source || call.result.change != work.reply.change || call.result.evidence != work.reply.evidence || call.pending != a.pendingTool || a.pendingTool == nil || !reflect.DeepEqual(call.request, *a.pendingTool) || !call.variables.Equal(a.Variables) {
			return nil
		}
		change := work.reply.change
		if change.target != work.change.target || change.Content != work.change.Content || change.before.State != work.change.before.State {
			return nil
		}

		asks, _ := a.changeAsks(work.change.target)
		current = work.authorized || !asks || work.change.asks
		return nil
	})
	select {
	case <-a.done:
		return false
	default:
		return current
	}
}

// finishCapturedChange separates physical outcome from durable settlement and caller publication.
func (a *App) finishCapturedChange(operation *historyOperation, kind string, result historyResult) tea.Cmd {
	work := operation.file
	if result.identity.count != 0 {
		work.identity = result.identity
	}
	if kind != "prepare" {
		work.mutation, work.progress = result.mutation, result.progress
	}
	if result.err != nil {
		if work.identity.count == 0 {
			work.mutation.err = result.err
			return a.releaseHistory(a.publishCapturedChange(operation))
		}
		operation.owner.notice = "file history save failed: " + result.err.Error() + " · retry file history before continuing"
		if work.editor != nil {
			operation.owner.notice += " · edit retained at " + work.editor.message.File.Path
		}
		return nil
	}

	if kind == "prepare" {
		if result.identity.count == 0 {
			work.mutation.err = context.Canceled
			return a.releaseHistory(a.publishCapturedChange(operation))
		}
		if !a.capturedChangeCurrent(operation) {
			work.revoked = true
			a.cancelCapturedCaller(operation)
			work.mutation.err = context.Canceled
			work.progress = &captureProgress{identity: work.identity, outcomes: []captureOutcome{{status: "cancelled"}}}
			return a.dispatchCapturedChange(operation, "reconcile", result.history)
		}

		var err error
		a.within(operation.owner, func() tea.Cmd {
			err = a.referencePromptRoot(result.prompt)
			if err == nil {
				candidate := a.Session.Clone()
				candidate.FileHistory = operation.root
				err = operation.storage.Save(candidate)
				if err == nil {
					a.Session = candidate
				}
			}
			return nil
		})
		if err != nil {
			operation.owner.notice = "file history reference failed: " + err.Error() + " · retry file history before continuing"
			if work.editor != nil {
				operation.owner.notice += " · edit retained at " + work.editor.message.File.Path
			}
			return nil
		}
		work.authorized = true
		return a.dispatchCapturedChange(operation, "apply", result.history)
	}

	return a.releaseHistory(a.publishCapturedChange(operation))
}

// publishCapturedChange keeps the saved outcome separate from an editor's deferred input.
func (a *App) publishCapturedChange(operation *historyOperation) tea.Cmd {
	work := operation.file
	current := a.capturedChangeCurrent(operation)
	continueEditor := work.editor != nil && a.editorOrigin == work.editor.origin && !work.editor.origin.invalid
	var cmd tea.Cmd
	if current {
		cmd = a.within(operation.owner, func() tea.Cmd {
			if work.reply.call == nil {
				return a.publishCapturedEditor(operation)
			}
			work.reply.change.committing = false
			return a.finishChange(work.reply, work.mutation)
		})
	} else {
		a.cancelCapturedCaller(operation)
	}
	if work.editor != nil {
		return a.settleCapturedEditor(operation, cmd, current && continueEditor)
	}
	return cmd
}

// cancelCapturedCaller retires only the original request, preserving a newer turn.
func (a *App) cancelCapturedCaller(operation *historyOperation) {
	if operation.file.reply.call == nil || !slices.Contains(a.conversations(), operation.owner) {
		return
	}
	a.within(operation.owner, func() tea.Cmd {
		a.reconcileCall()
		if a.call == operation.file.reply.call {
			a.declineChange()
		}
		return nil
	})
}

// retryCapturedChange reconciles the original receipt without repeating an authorized effect.
func (a *App) retryCapturedChange() tea.Cmd {
	operation := a.historyWork
	if operation == nil || operation.file == nil || operation.phase != nil {
		return nil
	}
	kind := "prepare"
	if operation.file.progress != nil {
		kind = "reconcile"
	}
	return a.dispatchCapturedChange(operation, kind, nil)
}

// revokeCapturedChange never cancels metadata settlement for an authorized effect.
func (a *App) revokeCapturedChange(call *toolCall) {
	if operation := a.historyWork; operation != nil && operation.file != nil && operation.file.reply.call == call {
		operation.file.revoked = true
		if !operation.file.authorized && operation.phase != nil && operation.phase.kind == "prepare" {
			operation.phase.cancel()
		}
	}
}

func (a *App) changeAuthorized() bool {
	operation := a.historyWork
	return a.call != nil && operation != nil && operation.file != nil && operation.file.reply.call == a.call && operation.file.authorized
}
