package ui

import (
	"context"
	"slices"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/store"
	"github.com/erdajt/wraith/internal/variables"
)

type historyAvailability struct {
	commands            []string
	restore, unresolved bool
}

const (
	historyInspectionPending = "command evidence waits for file history inspection · /retry or /file-recovery"
	historyRecoveryPending   = "command evidence waits for file recovery · /file-recovery"
	historyUnresolved        = "file history remains unresolved · settle it with /retry or /file-recovery"
	historyUnsaved           = "file history could not be saved · /retry tries again"
)

type historyReadiness struct {
	storage                  store.Store
	root, session, reference string
	live, required           bool
	known, failed            bool
	available                historyAvailability
}

// inspectHistoryAvailability drops file images and labels before delivery readiness returns to the actor.
func inspectHistoryAvailability(history session.FileHistory) (historyAvailability, error) {
	inspection, err := inspectRecovery(history, variables.Snapshot{})
	if err != nil {
		return historyAvailability{}, err
	}
	available := historyAvailability{restore: inspection.restore != nil, unresolved: len(inspection.actions) > 0}
	for _, action := range inspection.actions {
		if action.kind == "command" {
			available.commands = append(available.commands, action.identity.action)
		}
	}
	return available, nil
}

func (a *App) prepareHistoryReadiness(operation *historyOperation) {
	state := &historyReadiness{storage: operation.storage, root: operation.root, session: a.Session.ID, reference: a.Session.FileHistory, live: operation.live, required: operation.required}
	operation.readiness, a.readiness = state, state
}

func (a *App) readinessCurrent(state *historyReadiness) bool {
	if state == nil || a.readiness != state || state.storage != a.Store || state.session != a.Session.ID || state.reference != a.Session.FileHistory {
		return false
	}
	current := a.newHistoryOperation()
	return state.root == current.root && state.live == current.live && state.required == current.required
}

// readPendingHistory inspects reconstructed evidence once; failed reads wait for an explicit retry.
func (a *App) readPendingHistory() tea.Cmd {
	if a.historyWork != nil || a.promptReady() || a.admission != nil && a.admission.failed || a.readinessCurrent(a.readiness) && a.readiness.known {
		return nil
	}
	needed := false
	for id, record := range a.pendingRuns {
		if a.recoveredRuns[id] && record.Session == a.Session.ID {
			needed = true
			break
		}
	}
	if !needed {
		return nil
	}

	operation := a.newHistoryOperation()
	a.prepareHistoryReadiness(operation)
	ctx, cancel := context.WithCancel(context.Background())
	phase := &historyPhase{cancel: cancel, result: make(chan historyResult, 1)}
	operation.phase, a.historyWork = phase, operation
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		history, result := readHistoryRoot(ctx, operation)
		if result.err == nil {
			result.available, result.err = inspectHistoryAvailability(history)
		}
		result.root, result.source = nil, nil
		phase.result <- historyResult{prompt: result}
		a.post(historyReadyMsg{operation: operation, phase: phase})
	}()
	return a.next()
}

func (a *App) finishHistoryReadiness(result promptHistoryMsg) tea.Cmd {
	operation := result.read
	if !a.retireHistory(operation) {
		return nil
	}
	current := false
	if slices.Contains(a.conversations(), operation.owner) {
		a.within(operation.owner, func() tea.Cmd {
			if !a.readinessCurrent(operation.readiness) {
				return nil
			}
			current = true
			a.readiness.known, a.readiness.failed = true, result.err != nil
			a.readiness.available = result.available
			if notice := a.historyReadinessNotice(); notice != "" {
				a.notice = notice
			} else if a.notice == historyInspectionPending || a.notice == historyRecoveryPending {
				a.notice = ""
			}
			return nil
		})
	}
	if current {
		return a.within(operation.owner, a.advance)
	}
	return a.advanceHistory()
}

func (a *App) recoveredRunReady(id string) bool {
	if !a.recoveredRuns[id] {
		return true
	}
	state := a.readiness
	return a.readinessCurrent(state) && state.known && !state.failed && !state.available.restore && !slices.Contains(state.available.commands, id)
}

func (a *App) historyReadinessNotice() string {
	if !a.readinessCurrent(a.readiness) || !a.readiness.known {
		return ""
	}
	for id, record := range a.pendingRuns {
		if record.Session == a.Session.ID && !a.recoveredRunReady(id) && !slices.Contains(a.Session.DeliveredRuns, id) {
			if a.readiness.failed {
				return historyInspectionPending
			}
			return historyRecoveryPending
		}
	}
	return ""
}

// invalidateHistoryReadiness refreshes only owners whose inspected root was changed by a settled operation.
func (a *App) invalidateHistoryReadiness(operation *historyOperation) {
	for _, owner := range a.conversations() {
		if state := owner.readiness; state != nil && state.storage == operation.storage && state.root == operation.root {
			owner.readiness = nil
		}
	}
}
