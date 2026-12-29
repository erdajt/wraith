package ui

import "context"

// cancelHistoryForClose revokes new effects without interrupting an accepted outcome's save.
func (a *App) cancelHistoryForClose() {
	operation := a.historyWork
	if operation == nil || operation.phase == nil {
		return
	}
	cancel := true
	switch {
	case operation.file != nil:
		operation.file.revoked = true
		cancel = !operation.file.authorized
	case operation.command != nil:
		operation.command.revoked = true
		cancel = operation.command.job == nil && operation.command.observation == nil
	case operation.undo != nil:
		operation.undo.revoked = true
		cancel = operation.phase.kind == "prepare" || operation.phase.kind == "inspect" || operation.phase.kind == "recover"
	case operation.recovery != nil:
		cancel = operation.recovery.identity.count == 0
	}
	if cancel {
		operation.phase.cancel()
	}
}

// closeHistory settles joined workers without publishing replies or authorizing another effect.
func (a *App) closeHistory() {
	operation := a.historyWork
	a.historyWork = nil
	handled := ""
	if operation != nil {
		if phase := operation.phase; phase != nil {
			result := <-phase.result
			phase.cancel()
			operation.phase = nil
			switch {
			case operation.file != nil:
				if result.identity.count != 0 {
					operation.file.identity = result.identity
				}
				if phase.kind != "prepare" {
					operation.file.mutation, operation.file.progress = result.mutation, result.progress
				}
			case operation.command != nil:
				if result.identity.count != 0 {
					operation.command.identity = result.identity
				}
				if result.command != nil {
					operation.command.observation = result.command
				}
			case operation.undo != nil && result.undo != nil:
				operation.undo.request, operation.undo.finish, operation.undo.progress = result.undo.request, result.undo.finish, result.undo.progress
			case operation.recovery != nil && result.recovery != nil:
				operation.recovery.adoption = result.recovery.adoption
			}
		}
		if operation.command != nil && operation.command.job != nil {
			handled = operation.command.identity.action
		}
		if err := settleClosedHistory(operation); err != nil {
			a.notice = "file history remains unresolved · reopen file recovery"
		}
		if operation.file != nil {
			a.discardClosedEditor(operation.file)
		}
	}
	if a.pendingFileEdit != nil {
		a.discardClosedEditor(a.pendingFileEdit.file)
		a.pendingFileEdit = nil
	}

	if a.jobs == nil {
		return
	}
	for _, job := range a.jobs.Snapshot() {
		receipt := a.capturedJobs[job.Record.ID]
		if receipt == nil || job.Record.ID == handled || job.Record.Finished.IsZero() {
			continue
		}
		operation := &historyOperation{root: receipt.identity.root, storage: receipt.storage, command: &commandCaptureWork{identity: receipt.identity, job: &job, receipt: receipt}}
		if err := settleClosedHistory(operation); err != nil {
			a.notice = "command file history remains unresolved · reopen file recovery"
		}
	}
}

// settleClosedHistory only reconciles known outcomes or cancels an exact unstarted reservation.
func settleClosedHistory(operation *historyOperation) error {
	var progress *captureProgress
	var identity captureIdentity
	switch {
	case operation.file != nil:
		work := operation.file
		if work.progress == nil && work.authorized {
			return nil
		}
		identity, progress = work.identity, work.progress
	case operation.command != nil:
		identity = operation.command.identity
		if observation := operation.command.observation; observation != nil {
			progress = &observation.progress
		}
	case operation.undo != nil:
		if operation.undo.finish.count == 0 {
			return nil
		}
	case operation.recovery != nil:
		if operation.recovery.adoption == nil {
			return nil
		}
	default:
		return nil
	}
	if (operation.file != nil || operation.command != nil) && identity.count == 0 {
		return nil
	}

	ctx := context.Background()
	history, err := operation.storage.FileHistoryContext(ctx, operation.root)
	if err != nil {
		return err
	}
	if progress != nil {
		return saveCaptureProgress(operation.storage, &history, *progress)
	}
	if work := operation.undo; work != nil {
		if err := undoRestoreRecords(history, *work); err != nil {
			return err
		}
		if work.progress != nil {
			if err := saveRestoreProgress(operation.storage, &history, *work.progress); err != nil {
				return err
			}
		}
		finish := work.finish
		finish.abandon = true
		return finishRestore(ctx, operation.storage, &history, finish)
	}
	if work := operation.recovery; work != nil {
		return saveCaptureAdoption(operation.storage, &history, *work.adoption)
	}
	if work := operation.command; work != nil && work.job != nil {
		observation, err := observeCapturedCommand(history, identity, true, work.receipt.values)
		if err != nil {
			return err
		}
		return saveCaptureProgress(operation.storage, &history, observation.progress)
	}

	if operation.file != nil {
		_, err = capturedChangeRecord(history, identity, operation.file.change)
	} else {
		_, err = capturedCommandRecords(history, identity, operation.command.record)
	}
	if err != nil {
		return err
	}
	outcomes := make([]captureOutcome, identity.count)
	for i := range outcomes {
		outcomes[i].status = "cancelled"
	}
	return saveCaptureProgress(operation.storage, &history, captureProgress{identity: identity, outcomes: outcomes})
}

// discardClosedEditor preserves recovery bytes and disposes continuations without replaying them.
func (a *App) discardClosedEditor(work *fileCaptureWork) {
	if work.editor == nil {
		return
	}
	completion := work.editor
	completion.origin.invalid = true
	for _, message := range completion.pending {
		a.discardEditorTail(message)
		if effect, ok := message.(pluginResultMsg); ok {
			pending := remainingPluginSchedules(effect)
			if pending.Runtime != nil {
				pending.Runtime.DiscardScheduled(pending.IDs)
			}
		}
	}
	completion.pending = nil
}
