package ui

import (
	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/variables"
)

type restoreRecovery struct {
	finish             restoreFinish
	writer, generation string
	sequence           uint64
	label              string
	stopped            bool
	ambiguous          bool
}

func inspectRestoreRecovery(history session.FileHistory, values variables.Snapshot) (*restoreRecovery, error) {
	intent := history.Restore
	first := history.Records[intent.First-history.Low]
	restore := &restoreRecovery{finish: restoreFinish{root: history.Root, action: intent.Action, first: intent.First, count: intent.Count}, writer: first.Writer, generation: first.Generation}
	work := undoRestoreWork{request: restoreRequest{writer: first.Writer, generation: first.Generation}, finish: restore.finish}
	if err := undoRestoreRecords(history, work); err != nil {
		return nil, err
	}
	for _, record := range history.Records[intent.First-history.Low:] {
		if restore.sequence == 0 && (record.Status == "pending" || record.Status == "uncertain") {
			restore.sequence = record.Sequence
			restore.label = recoveryLabel(record.Path, values)
			restore.ambiguous = record.Status == "uncertain" || intent.Applying != 0
		}
		restore.stopped = restore.stopped || record.Status == "invalidated" || record.Status == "cancelled"
	}
	return restore, nil
}

// chooseRestoreRecovery consumes the inspected menu before reusing the existing restore worker.
func (a *App) chooseRestoreRecovery(m *menu, choice string) tea.Cmd {
	state, restore := m.Recovery, m.Recovery.inspection.restore
	if choice == "restore-adopt" && restore.sequence != 0 {
		state.menu = &menu{Kind: "restore-adoption", Title: "keep current file and stop restoration", Recovery: state, Items: []item{{Label: "adopt current state · cancel remaining unstarted changes", Value: "restore-adopt-confirm"}, {Label: "cancel", Value: "cancel"}}}
		a.popup = state.menu
		return nil
	}
	if choice != "restore-retry" && choice != "restore-adopt-confirm" && choice != "restore-stop" && choice != "restore-finish" {
		return nil
	}
	if a.historyWork != nil || !a.undoQuiescent() {
		a.popup = m
		a.notice = "wait for commands, responses and file edits before recovering a restoration"
		return nil
	}

	operation := a.newHistoryOperation()
	work := &undoRestoreWork{request: restoreRequest{writer: restore.writer, generation: restore.generation, action: restore.finish.action}, ownerSession: state.session, ownerGeneration: state.generation, values: state.values, finish: restore.finish}
	work.finish.abandon = choice == "restore-stop" || choice == "restore-adopt-confirm"
	kind := "finish"
	if choice == "restore-retry" || choice == "restore-adopt-confirm" {
		work.resolution = restoreResolution{root: state.root, action: restore.finish.action, sequence: restore.sequence, adopt: choice == "restore-adopt-confirm"}
		kind = "resolve"
	}
	operation.undo = work
	a.recovery, a.historyWork = nil, operation
	return a.dispatchHistoryUndo(operation, kind, nil)
}
