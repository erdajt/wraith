package ui

import (
	tea "github.com/charmbracelet/bubbletea"
)

// restoreKind puts the files of the last recorded turn back for a package.
const restoreKind = "files.restore"

// startRestore puts back the files of the conversation on screen. it waits for a reply that is being written, and
// touches no file once the package that asked is gone.
func (a *App) startRestore(state *workspaceQueryState) tea.Cmd {
	refuse := func(code, reason string) tea.Cmd {
		return a.deliverWorkspaceQuery(workspaceQueryMsg{state: state, data: workspaceQueryResult(state.query, nil, queryFailure{code, reason})})
	}
	if state.query.Invocation != "" {
		return refuse("refused", "a tool, hook or gate cannot put files back")
	}
	for _, other := range a.pluginQueries {
		if other != state && other.query.Kind == restoreKind {
			return refuse("busy", "files are being put back already")
		}
	}

	restore := func() tea.Cmd {
		if state.cancelled || !workspaceQueryLive(state.runtime, state.query) {
			return refuse("cancelled", "")
		}
		if err := a.restorable(); err != nil {
			return refuse("busy", err.Error())
		}
		cmd := a.startHistoryUndo(a.Config.Execution.FileHistoryBytes, a.Config.Execution.FileHistoryRecords)
		if a.historyWork == nil {
			return refuse("cancelled", "")
		}
		a.historyWork.undo.asked = state
		return cmd
	}
	if a.busy && a.historyWork == nil {
		return a.afterTurn("restore", "putting files back", restore)
	}
	return restore()
}

// answers keeps what a package that asked is told of the files, once. what goes on after a failed step is told by file
// recovery.
func (w *undoRestoreWork) answers(result any, err error) {
	if state := w.asked; state != nil {
		w.asked, w.answer = nil, &workspaceQueryMsg{state: state, data: workspaceQueryResult(state.query, result, err)}
	}
}
