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
	settle         func(beginning, error) tea.Cmd
	again          func() tea.Cmd
	root           string
	live, required bool
	storage        store.Store
	phase          *historyPhase
	file           *fileCaptureWork
	command        *commandCaptureWork
	undo           *undoRestoreWork
	recovery       *recoveryWork
	readiness      *historyReadiness
	sharing        *historyShare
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
	sharing  *shareInspection
	err      error
}

type historyReadyMsg struct {
	operation *historyOperation
	phase     *historyPhase
}

func (a *App) ownsHistory(owner *conversation) bool {
	if a.historyWork != nil && a.historyWork.intent == nil && a.historyWork.readiness == nil && a.historyWork.sharing == nil && a.historyWork.owner == owner || a.pendingFileEdit != nil && a.pendingFileEdit.owner == owner {
		return true
	}
	for _, receipt := range a.capturedJobs {
		if receipt.owner == owner {
			return true
		}
	}
	return false
}

// retireHistory releases only a completed operation, before its caller can acquire the slot.
func (a *App) retireHistory(operation *historyOperation) bool {
	if operation == nil || a.historyWork != operation || operation.phase != nil {
		return false
	}
	a.historyWork = nil
	return true
}

// advanceHistory gives durable outcomes priority over accepted edits and new prompt reads.
func (a *App) advanceHistory() tea.Cmd {
	if a.historyWork != nil {
		return nil
	}
	select {
	case <-a.done:
		return nil
	default:
	}
	cmds := []tea.Cmd{a.startCapturedJob()}
	if a.historyWork != nil {
		return tea.Batch(cmds...)
	}
	cmds = append(cmds, a.startPendingFileEdit())
	if a.historyWork != nil {
		return tea.Batch(cmds...)
	}
	cmds = append(cmds, a.startWaitingJob())
	if a.historyWork != nil {
		return tea.Batch(cmds...)
	}
	for _, owner := range a.conversations() {
		cmds = append(cmds, a.within(owner, a.readPendingHistory))
		if a.historyWork != nil {
			return tea.Batch(cmds...)
		}
	}
	for _, owner := range a.conversations() {
		cmds = append(cmds, a.within(owner, a.advancePrompt))
		if a.historyWork != nil {
			break
		}
	}
	return tea.Batch(cmds...)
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
		if operation.sharing != nil {
			return a.finishHistoryShare(operation, result)
		}
		if operation.intent == nil && operation.readiness != nil {
			return a.finishHistoryReadiness(result.prompt)
		}
		return a.finishPromptHistory(result.prompt)
	default:
		return nil
	}
}
