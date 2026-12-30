package ui

import (
	"context"
	"errors"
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

// startCapturedChange freezes the original permission while reserving its history asynchronously. an edit of the
// user's waits for work on file history instead of being lost to it.
func (a *App) startCapturedChange(reply toolReplyMsg, maxBytes, maxRecords int) tea.Cmd {
	a.reconcileCall()
	c := reply.change
	if a.made() == nil || a.made() != reply.call || c == nil || !c.prepared || c.settled || c.committing {
		return nil
	}
	a.made().result = &reply
	if c.editor == nil && (a.historyWork != nil || a.admission != nil) {
		return nil
	}
	select {
	case <-a.done:
		return nil
	default:
	}

	c.committing = true
	operation := a.newHistoryOperation()
	operation.file = &fileCaptureWork{editor: c.editor, reply: reply, source: a.made().result, change: *c, request: captureRequest{writer: a.Session.ID, generation: a.generation, action: session.ID(), kind: "host", group: a.captureGroup(operation.root)}, maxBytes: maxBytes, maxRecords: maxRecords}
	if c.editor != nil {
		a.pendingFileEdit = operation
		return nil
	}
	a.historyWork, a.popup = operation, nil
	return a.dispatchCapturedChange(operation, "prepare", nil)
}

// newHistoryOperation freezes storage and root reference requirements for one writer.
func (a *App) newHistoryOperation() *historyOperation {
	root := a.Session.Parent
	if root == "" {
		root = a.Session.ID
	}
	operation := &historyOperation{owner: a.conversation, root: root, storage: a.Store, required: a.Session.FileHistory != ""}
	if owner := a.conversationOf(root); owner != nil {
		operation.live = true
		operation.required = operation.required || owner.Session.FileHistory != ""
	}
	return operation
}

// captureGroup uses only provenance committed with this accepted turn.
func (a *App) captureGroup(root string) uint64 {
	if a.captureRoot == root && a.captureGeneration == a.generation {
		return a.captureBoundary
	}
	return 0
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
			var loaded session.FileHistory
			if kind == "prepare" {
				loaded, result.prompt = loadHistoryRoot(ctx, operation)
				result.err = result.prompt.err
			} else {
				loaded, result.err = operation.storage.FileHistoryContext(ctx, operation.root)
			}
			history = &loaded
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
		if root != operation.root || a.Session.ID != call.session || a.generation != call.generation || a.made() != call || call.runtime != a.plugins || a.agentStopped {
			return nil
		}
		if call.result != work.source || call.result.change != work.reply.change || call.result.evidence != work.reply.evidence || !call.variables.Equal(a.Variables) {
			return nil
		}
		change := work.reply.change
		if change.target != work.change.target || change.Content != work.change.Content || change.before.State != work.change.before.State {
			return nil
		}

		current = work.authorized || a.permitted(a.taken()) && (change.standing == nil || change.standing())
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
			return a.completeCapturedChange(operation)
		}
		a.noticeCapturedChange(operation, "file history save failed: "+result.err.Error()+" · /retry before continuing")
		return nil
	}

	if kind == "prepare" {
		if result.identity.count == 0 {
			work.mutation.err = context.Canceled
			return a.completeCapturedChange(operation)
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
			err = a.referenceCaptureRoot(result.prompt)
			return nil
		})
		if err != nil {
			a.noticeCapturedChange(operation, "file history reference failed: "+err.Error()+" · /retry before continuing")
			return nil
		}
		work.authorized = true
		return a.dispatchCapturedChange(operation, "apply", result.history)
	}

	return a.completeCapturedChange(operation)
}

func (a *App) completeCapturedChange(operation *historyOperation) tea.Cmd {
	if operation.file.identity.count > 0 {
		a.invalidateHistoryReadiness(operation)
	}
	if !a.retireHistory(operation) {
		return nil
	}
	return tea.Batch(a.publishCapturedChange(operation), a.advanceHistory())
}

func (a *App) noticeCapturedChange(operation *historyOperation, text string) {
	work := operation.file
	generation := work.request.generation
	if work.editor != nil {
		generation = work.editor.generation
	}
	if !slices.Contains(a.conversations(), operation.owner) || operation.owner.Session.ID != work.request.writer || operation.owner.generation != generation {
		return
	}
	values := operation.owner.Variables
	if work.editor != nil {
		values = work.editor.origin.variables
		text += " · edit retained at " + work.editor.message.File.Path
	} else if work.reply.call != nil {
		values = work.reply.call.variables
	}
	operation.owner.notice = operation.owner.Variables.Redact(values.Redact(text))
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

// cancelCapturedCaller retires only the original request, preserving a newer turn, and tells what became of the file.
func (a *App) cancelCapturedCaller(operation *historyOperation) {
	if operation.file.reply.call == nil || !slices.Contains(a.conversations(), operation.owner) {
		return
	}
	a.within(operation.owner, func() tea.Cmd {
		call, outcome := operation.file.reply.call, operation.file.mutation
		if a.made() == call {
			c := operation.file.reply.change
			c.committing, c.settled, c.uncertain = !outcome.written, outcome.written, outcome.written && outcome.err != nil
		}
		a.reconcileCall()
		if a.made() == call {
			a.notice = "something changed in the workspace · the turn was stopped"
			a.giveUpCall("something changed in the workspace", "something changed in the workspace")
			a.stopAgent("context")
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
	select {
	case <-a.done:
		return nil
	default:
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
	return a.made() != nil && operation != nil && operation.file != nil && operation.file.reply.call == a.made() && operation.file.authorized
}
