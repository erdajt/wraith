package ui

import (
	"context"
	"fmt"
	"slices"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/store"
	"github.com/erdajt/wraith/internal/variables"
)

type historyRecovery struct {
	owner                     *conversation
	storage                   store.Store
	root, session, generation string
	values                    variables.Snapshot
	inspection                recoveryInspection
	menu                      *menu
	failed                    bool
	warning                   string
}

type recoveryAction struct {
	identity captureIdentity
	kind     string
	label    string
	left     int
}

type recoveryInspection struct {
	actions []recoveryAction
	restore *restoreRecovery
}

type recoveryWork struct {
	state    *historyRecovery
	identity captureIdentity
	adoption *captureAdoption
}

type recoveryResult struct {
	inspection recoveryInspection
	adoption   *captureAdoption
}

// inspectRecovery keeps complete identities with one small label per unresolved action.
func inspectRecovery(history session.FileHistory, values variables.Snapshot) (recoveryInspection, error) {
	result := recoveryInspection{}
	if history.Restore != nil {
		var err error
		result.restore, err = inspectRestoreRecovery(history, values)
		if err != nil {
			return result, err
		}
	}
	for i := 0; i < len(history.Records); {
		first := history.Records[i]
		end := i + 1
		for end < len(history.Records) && history.Records[end].Action == first.Action {
			end++
		}
		if first.Kind != "restore" {
			identity := captureIdentity{root: history.Root, writer: first.Writer, generation: first.Generation, action: first.Action, first: first.Sequence, count: end - i}
			records, err := originalCaptureRecords(history, identity)
			if err != nil {
				return recoveryInspection{}, err
			}
			action := recoveryAction{identity: identity, kind: first.Kind}
			for _, record := range records {
				if record.Status == "pending" || record.Status == "uncertain" {
					if action.left == 0 {
						action.label = recoveryLabel(record.Path, values)
					}
					action.left++
				}
			}
			if action.left > 0 {
				result.actions = append(result.actions, action)
			}
		}
		i = end
	}
	return result, nil
}

func recoveryLabel(path string, values variables.Snapshot) string {
	label := values.Redact(path)
	if utf8.RuneCountInString(label) > 96 {
		label = string([]rune(label)[:95]) + "…"
	}
	return label
}

func (a *App) recoveryCurrent(state *historyRecovery) bool {
	if state == nil || a.Store != state.storage || !slices.Contains(a.conversations(), state.owner) || state.owner.recovery != state || state.owner.Session.ID != state.session || state.owner.generation != state.generation {
		return false
	}
	root := state.owner.Session.Parent
	if root == "" {
		root = state.owner.Session.ID
	}
	select {
	case <-a.done:
		return false
	default:
		return root == state.root
	}
}

// openHistoryRecovery starts explicit inspection without adopting or replaying interrupted effects.
func (a *App) openHistoryRecovery() tea.Cmd {
	if operation := a.historyWork; operation != nil && operation.undo != nil && operation.phase == nil && operation.owner == a.conversation && a.undoOwnerCurrent(operation) {
		work := operation.undo
		if work.finish.count == 0 && work.progress == nil {
			if !a.retireHistory(operation) {
				return nil
			}
		} else {
			state := &historyRecovery{owner: operation.owner, storage: operation.storage, root: operation.root, session: a.Session.ID, generation: a.generation, values: work.values}
			work.recovery, a.recovery = state, state
			a.loadingRecovery(state, "reconciling interrupted undo")
			return a.dispatchHistoryUndo(operation, "recover", nil)
		}
	}

	if a.historyWork != nil {
		a.notice = "file history is busy · finish or retry its current operation"
		return nil
	}
	select {
	case <-a.done:
		return nil
	default:
	}
	operation := a.newHistoryOperation()
	state := &historyRecovery{owner: operation.owner, storage: operation.storage, root: operation.root, session: a.Session.ID, generation: a.generation, values: a.Variables}
	operation.recovery = &recoveryWork{state: state}
	a.recovery, a.historyWork = state, operation
	a.loadingRecovery(state, "reading file history")
	return a.dispatchHistoryRecovery(operation)
}

func (a *App) loadingRecovery(state *historyRecovery, text string) {
	state.menu = &menu{Kind: "history-recovery", Title: "file recovery", Empty: text, Recovery: state}
	state.owner.popup = state.menu
}

func (a *App) dispatchHistoryRecovery(operation *historyOperation) tea.Cmd {
	ctx, cancel := context.WithCancel(context.Background())
	phase := &historyPhase{kind: "recovery", cancel: cancel, result: make(chan historyResult, 1)}
	operation.phase = phase
	work := *operation.recovery
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		outcome := &recoveryResult{adoption: work.adoption}
		result := historyResult{recovery: outcome}
		var history session.FileHistory
		if work.identity.count == 0 {
			var loaded promptHistoryMsg
			history, loaded = readHistoryRoot(ctx, operation)
			result.err = loaded.err
		} else {
			history, result.err = operation.storage.FileHistoryContext(ctx, operation.root)
			if result.err == nil && outcome.adoption == nil {
				outcome.adoption, result.err = observeCaptureAdoption(ctx, history, work.identity)
			}
			if result.err == nil {
				result.err = saveCaptureAdoption(operation.storage, &history, *outcome.adoption)
			}
		}
		if result.err == nil {
			outcome.inspection, result.err = inspectRecovery(history, work.state.values)
		}
		phase.result <- result
		a.post(historyReadyMsg{operation: operation, phase: phase})
	}()
	return a.next()
}

func (a *App) finishHistoryRecovery(operation *historyOperation, result historyResult) tea.Cmd {
	work, outcome := operation.recovery, result.recovery
	state := work.state
	work.adoption = outcome.adoption
	if result.err == nil && outcome.adoption != nil {
		a.invalidateHistoryReadiness(operation)
	}
	held := result.err != nil && work.identity.count != 0 && (work.adoption != nil || a.recoveryCurrent(state))
	if !held && !a.retireHistory(operation) {
		return nil
	}
	if a.recoveryCurrent(state) {
		state.failed = result.err != nil
		if result.err == nil {
			state.inspection = outcome.inspection
			state.warning = ""
			if outcome.adoption != nil {
				for _, after := range outcome.adoption.after {
					if after.status == "uncertain" {
						state.warning = "some files could not be inspected · their changes remain unresolved"
					}
				}
			}
		}
		if state.owner.popup == state.menu {
			a.showHistoryRecovery(state)
		}
	}
	if held {
		return nil
	}
	return a.advanceHistory()
}

func (a *App) showHistoryRecovery(state *historyRecovery) {
	m := &menu{Kind: "history-recovery", Title: "file recovery", Empty: "no interrupted file changes", Hints: state.warning, Recovery: state}
	switch {
	case state.failed:
		m.Empty = "file history could not be saved or inspected"
		m.Items = []item{{Label: "retry file recovery", Value: "retry"}}
	case state.inspection.restore != nil:
		restore := state.inspection.restore
		m.Title = "interrupted restoration"
		m.Hints = state.owner.Variables.Redact(restore.label)
		if restore.ambiguous {
			m.Hints += " · unresolved outcome"
		}
		if restore.sequence != 0 {
			if !restore.stopped {
				m.Items = append(m.Items, item{Label: "retry from the verified previous state", Value: "restore-retry"})
			}
			m.Items = append(m.Items, item{Label: "keep current file and stop restoration", Value: "restore-adopt"})
		}
		if restore.sequence != 0 || restore.stopped {
			m.Items = append(m.Items, item{Label: "stop unstarted changes", Value: "restore-stop"})
		} else {
			m.Items = append(m.Items, item{Label: "verify and finish restoration", Value: "restore-finish"})
			m.Items = append(m.Items, item{Label: "keep files as they are now and finish", Value: "restore-stop"})
		}
	default:
		for _, action := range state.inspection.actions {
			label := fmt.Sprintf("%s · %s · %d unresolved", action.kind, state.owner.Variables.Redact(action.label), action.left)
			m.Items = append(m.Items, item{Label: label, Value: action.identity.action})
		}
	}
	state.menu, state.owner.popup = m, m
}

func (a *App) chooseHistoryRecovery(m *menu, choice string) tea.Cmd {
	state := m.Recovery
	if !a.recoveryCurrent(state) || a.conversation != state.owner || state.menu != m {
		return nil
	}
	if choice == "retry" {
		if a.historyWork == nil {
			return a.openHistoryRecovery()
		}
		a.popup = m
		if a.historyWork.undo != nil && a.historyWork.undo.recovery == state {
			return a.retryHistoryUndo()
		}
		return a.retryHistoryRecovery()
	}
	if state.inspection.restore != nil {
		return a.chooseRestoreRecovery(m, choice)
	}
	if m.Kind == "history-recovery" {
		for _, action := range state.inspection.actions {
			if action.identity.action == choice {
				state.menu = &menu{Kind: "capture-adoption", Title: "keep current files", Recovery: state, Capture: action.identity, Items: []item{{Label: "adopt current state · give up rollback across this action", Value: "adopt"}, {Label: "cancel", Value: "cancel"}}}
				a.popup = state.menu
				break
			}
		}
		return nil
	}
	if choice != "adopt" {
		return nil
	}
	if a.historyWork != nil || !a.undoQuiescent() {
		a.popup = m
		a.notice = "wait for commands, responses and file edits before adopting current files"
		return nil
	}
	operation := a.newHistoryOperation()
	operation.recovery = &recoveryWork{state: state, identity: m.Capture}
	a.historyWork = operation
	a.loadingRecovery(state, "saving current file states")
	return a.dispatchHistoryRecovery(operation)
}

// retryHistoryRecovery reconciles retained observations even when their original UI has gone away.
func (a *App) retryHistoryRecovery() tea.Cmd {
	operation := a.historyWork
	if operation == nil || operation.recovery == nil || operation.phase != nil {
		return nil
	}
	select {
	case <-a.done:
		return nil
	default:
	}
	work := operation.recovery
	if work.adoption == nil {
		if !a.recoveryCurrent(work.state) {
			if !a.retireHistory(operation) {
				return nil
			}
			return a.advanceHistory()
		}
		if !a.undoQuiescent() {
			return nil
		}
	}
	if a.recoveryCurrent(work.state) && work.state.owner.popup == work.state.menu {
		a.loadingRecovery(work.state, "retrying file recovery")
	}
	return a.dispatchHistoryRecovery(operation)
}
