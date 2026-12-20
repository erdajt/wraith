package ui

import (
	"context"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/store"
)

type historyOperation struct {
	owner          *conversation
	intent         *promptAdmission
	root           string
	live, required bool
	storage        store.Store
	phase          *historyPhase
	file           *fileCaptureWork
	command        *commandCaptureWork
	undo           *undoRestoreWork
	recovery       *recoveryWork
}

type historyPhase struct {
	kind   string
	cancel context.CancelFunc
	result chan historyResult
}

type historyResult struct {
	prompt   promptHistoryMsg
	history  *session.FileHistory
	identity captureIdentity
	mutation fileMutation
	progress *captureProgress
	command  *commandObservation
	undo     *undoRestoreResult
	recovery *recoveryResult
	err      error
}

type historyReadyMsg struct {
	operation *historyOperation
	phase     *historyPhase
}

// finishHistory consumes only the current dispatch's result, once.
func (a *App) finishHistory(message historyReadyMsg) tea.Cmd {
	operation := a.historyWork
	if operation == nil || operation != message.operation || operation.phase != message.phase || message.phase == nil {
		return nil
	}
	select {
	case result := <-message.phase.result:
		message.phase.cancel()
		operation.phase = nil
		if operation.file != nil {
			return a.finishCapturedChange(operation, message.phase.kind, result)
		}
		if operation.command != nil {
			return a.finishCapturedCommand(operation, message.phase.kind, result)
		}
		if operation.undo != nil {
			return a.finishHistoryUndo(operation, message.phase.kind, result)
		}
		if operation.recovery != nil {
			return a.finishHistoryRecovery(operation, result)
		}
		return a.finishPromptHistory(result.prompt)
	default:
		return nil
	}
}

// discardHistory releases the joined worker's result without an actor callback during shutdown.
func (a *App) discardHistory() {
	if operation := a.historyWork; operation != nil && operation.phase != nil {
		select {
		case <-operation.phase.result:
		default:
		}
		operation.phase = nil
	}
	a.historyWork = nil
}
