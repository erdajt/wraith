package ui

import (
	"context"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/store"
)

type historyOperation struct {
	owner          *conversation
	intent         *promptAdmission
	root           string
	live, required bool
	storage        store.Store
	phase          *historyPhase
}

type historyPhase struct {
	cancel context.CancelFunc
	result chan promptHistoryMsg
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
		return a.finishPromptHistory(result)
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
