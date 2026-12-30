package ui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/variables"
)

var errRestorationUnfinished = errors.New("an earlier restoration is unfinished · settle it with /file-recovery")

type undoRestoreWork struct {
	request              restoreRequest
	ownerSession         string
	ownerGeneration      string
	values               variables.Snapshot
	maxBytes, maxRecords int
	finish               restoreFinish
	progress             *restoreProgress
	resolution           restoreResolution
	conflicts            []string
	retry                string
	started              bool
	revoked              bool
	warning              error
	recovery             *historyRecovery
	fork                 *promptFork
	asked                *workspaceQueryState
	answer               *workspaceQueryMsg
}

type undoRestoreResult struct {
	request  restoreRequest
	finish   restoreFinish
	progress *restoreProgress
	back     []string
	gone     []string
	left     []string
	settled  bool
}

// startHistoryUndo reserves the latest original turn without falling back past consumed work.
func (a *App) startHistoryUndo(maxBytes, maxRecords int) tea.Cmd {
	return a.startRestoration(restoreSelection{writer: a.Session.ID}, nil, maxBytes, maxRecords)
}

// restorable reports why no file can be put back now.
func (a *App) restorable() error {
	if a.historyWork != nil {
		return errors.New("file history is busy · finish or recover it first")
	}
	if a.paused() && !a.storeDeliveries() {
		return errors.New(a.notice)
	}
	if !a.undoQuiescent() {
		return errors.New("wait for commands, responses and file edits to finish first")
	}
	return nil
}

// startRestoration puts back the files of one turn, or every captured file changed since a prompt's boundary.
// a fork waits for its files and opens after them. a result held back by a failed save is stored first.
func (a *App) startRestoration(selection restoreSelection, fork *promptFork, maxBytes, maxRecords int) tea.Cmd {
	if err := a.restorable(); err != nil {
		a.notice = err.Error()
		return nil
	}
	select {
	case <-a.done:
		return nil
	default:
	}

	operation := a.newHistoryOperation()
	operation.undo = &undoRestoreWork{request: restoreRequest{selection: selection, writer: a.Session.ID, generation: session.ID(), action: session.ID()}, fork: fork, ownerSession: a.Session.ID, ownerGeneration: a.generation, values: a.Variables, maxBytes: maxBytes, maxRecords: maxRecords}
	a.historyWork = operation
	if fork != nil {
		a.notice = "restoring files"
	}
	return a.dispatchHistoryUndo(operation, "prepare", nil)
}

// fileWritersActive includes jobs outside the current conversation and settled-but-unpublished outcomes.
func (a *App) fileWritersActive() bool {
	if a.pendingFileEdit != nil || len(a.capturedJobs) != 0 {
		return true
	}
	if a.jobs != nil {
		for _, job := range a.jobs.Snapshot() {
			if job.Record.Finished.IsZero() {
				return true
			}
		}
	}
	return false
}

func (a *App) undoQuiescent() bool {
	if a.editing || a.pendingFileEdit != nil || a.fileWritersActive() {
		return false
	}
	for _, owner := range a.conversations() {
		if owner.busy || owner.taken() != nil || owner.admission != nil || owner.held != nil {
			return false
		}
		if len(owner.queued) != 0 || owner.pendingAgent || owner.pendingPrompt != "" || owner.owed() {
			return false
		}
	}
	return true
}

// committed reports a restore to a prompt whose first file may already be written.
func (w *undoRestoreWork) committed() bool {
	return w.started && w.request.selection.boundary != 0
}

// name tells an undo from a restore to a prompt and from a restoration settled in file recovery.
func (w *undoRestoreWork) name() string {
	switch {
	case w.request.selection.boundary != 0:
		return "restore"
	case w.request.selection.writer != "":
		return "undo"
	}
	return "restoration"
}

// restorationAuthorized lets a committed restore finish, while an undo stops for any new work.
func (a *App) restorationAuthorized(operation *historyOperation) bool {
	if operation.undo.committed() {
		return a.Store == operation.storage && !a.fileWritersActive()
	}
	return a.undoOwnerCurrent(operation) && a.undoQuiescent()
}

func (a *App) undoOwnerCurrent(operation *historyOperation) bool {
	work := operation.undo
	if work.revoked || a.Store != operation.storage || !slices.Contains(a.conversations(), operation.owner) || operation.owner.Session.ID != work.ownerSession || operation.owner.generation != work.ownerGeneration {
		return false
	}
	root := operation.owner.Session.Parent
	if root == "" {
		root = operation.owner.Session.ID
	}
	select {
	case <-a.done:
		return false
	default:
		return root == operation.root
	}
}

// dispatchHistoryUndo transfers one allocation only when the actor must authorize another step.
func (a *App) dispatchHistoryUndo(operation *historyOperation, kind string, history *session.FileHistory) tea.Cmd {
	ctx, cancel := context.WithCancel(context.Background())
	phase := &historyPhase{kind: kind, cancel: cancel, result: make(chan historyResult, 1)}
	operation.phase = phase
	operation.undo.retry = kind
	work := *operation.undo
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		outcome := &undoRestoreResult{request: work.request, finish: work.finish, progress: work.progress, left: work.conflicts}
		result := historyResult{undo: outcome}
		if history == nil {
			var loaded session.FileHistory
			if kind == "prepare" && work.finish.count == 0 {
				var inspected promptHistoryMsg
				loaded, inspected = readHistoryRoot(ctx, operation)
				result.err = inspected.err
			} else {
				loaded, result.err = operation.storage.FileHistoryContext(ctx, operation.root)
			}
			history = &loaded
		}

		unreserved := kind == "recover" && history.Restore == nil && history.Next == work.finish.first
		if result.err == nil && kind != "prepare" && !unreserved {
			result.err = undoRestoreRecords(*history, work)
			if result.err == nil && kind != "finish" && kind != "recover" && history.Restore == nil {
				result.err = errors.New("file restoration no longer has an active intent")
			}
		}
		if result.err == nil {
			switch kind {
			case "prepare":
				result.err = prepareUndoHistory(ctx, operation, work, history, outcome)
			case "apply":
				outcome.progress, result.err = applyRestore(ctx, operation.storage, history)
			case "resolve":
				outcome.progress, result.err = resolveRestore(ctx, operation.storage, history, work.resolution)
			case "reconcile":
				result.err = saveRestoreProgress(operation.storage, history, *work.progress)
				if result.err == nil {
					outcome.progress = nil
				}
			case "recover":
				if work.progress != nil {
					result.err = saveRestoreProgress(operation.storage, history, *work.progress)
					if result.err == nil {
						outcome.progress = nil
					}
				}
				if result.err == nil && history.Restore == nil && !unreserved {
					finish := work.finish
					finish.abandon = true
					result.err = finishRestore(ctx, operation.storage, history, finish)
				}
				if result.err == nil {
					inspection := &recoveryResult{}
					inspection.inspection, result.err = inspectRecovery(*history, work.recovery.values)
					result.recovery = inspection
				}
			case "finish":
				result.err = finishRestore(ctx, operation.storage, history, work.finish)
				if result.err == nil {
					outcome.left, outcome.settled = slices.Clone(outcome.left), true
					for _, record := range history.Records[work.finish.first-history.Low:] {
						outcome.settled = outcome.settled && record.Status == "settled"
						current, err := pinnedFileImage(record.Path)
						if record.Status == "settled" && err == nil && current.State == *record.After {
							outcome.back = append(outcome.back, record.Path)
							if !current.State.Exists {
								outcome.gone = append(outcome.gone, record.Path)
							}
						} else {
							outcome.left = append(outcome.left, record.Path)
						}
					}
				}
			}
		}
		if result.err == nil && kind != "finish" && kind != "recover" {
			result.history = history
		}
		phase.result <- result
		a.post(historyReadyMsg{operation: operation, phase: phase})
	}()
	return a.next()
}

func prepareUndoHistory(ctx context.Context, operation *historyOperation, work undoRestoreWork, history *session.FileHistory, outcome *undoRestoreResult) error {
	if history.Restore != nil {
		if work.finish.count == 0 {
			return errRestorationUnfinished
		}
		if err := undoRestoreRecords(*history, work); err != nil {
			return err
		}
		for _, record := range history.Records[work.finish.first-history.Low:] {
			if record.Status != "pending" {
				return errors.New("undo preparation no longer has only unstarted effects")
			}
		}
		if history.Restore.Applying != 0 {
			return errors.New("undo preparation has an unresolved effect")
		}
		return operation.storage.SaveFileHistory(*history)
	}
	if work.finish.count != 0 && history.Next != work.finish.first {
		return errors.New("undo reservation no longer matches the saved history boundary")
	}
	if work.revoked || work.finish.abandon {
		outcome.finish = restoreFinish{abandon: work.finish.abandon}
		return nil
	}
	if outcome.request.selection.boundary == 0 && outcome.request.selection.generation == "" {
		for i := len(history.Records) - 1; i >= 0; i-- {
			record := history.Records[i]
			if record.Writer == work.request.writer && (record.Kind == "host" || record.Kind == "command") {
				outcome.request.selection.generation = record.Generation
				break
			}
		}
		if outcome.request.selection.generation == "" {
			return nil
		}
	}

	candidate, conflicts, err := prepareRestore(ctx, *history, outcome.request, work.maxBytes, work.maxRecords)
	outcome.left = conflicts
	if err != nil {
		return err
	}
	if candidate.Restore == nil {
		if work.finish.count != 0 {
			return errors.New("undo reservation disappeared during retry")
		}
		return nil
	}
	intent := candidate.Restore
	finish := restoreFinish{root: operation.root, action: intent.Action, first: intent.First, count: intent.Count, abandon: work.finish.abandon}
	if work.finish.count != 0 && finish != work.finish {
		return errors.New("undo reservation moved during retry")
	}
	*history, outcome.finish = candidate, finish
	return operation.storage.SaveFileHistory(*history)
}

func undoRestoreRecords(history session.FileHistory, work undoRestoreWork) error {
	finish, intent := work.finish, history.Restore
	if finish.count <= 0 || finish.count > session.MaxHistoryRecords || finish.root != history.Root || finish.first < history.Low || finish.first >= history.Next || uint64(finish.count) != history.Next-finish.first || intent != nil && (intent.Action != finish.action || intent.First != finish.first || intent.Count != finish.count) {
		return errors.New("undo history belongs to another restoration")
	}
	for _, record := range history.Records[finish.first-history.Low:] {
		if record.Kind != "restore" || record.Action != finish.action || record.Group != finish.first || record.Writer != work.request.writer || record.Generation != work.request.generation {
			return errors.New("undo effects no longer match the original request")
		}
	}
	return nil
}

// finishHistoryUndo goes on after a step, and tells a package that asked what became of the files.
func (a *App) finishHistoryUndo(operation *historyOperation, kind string, result historyResult) tea.Cmd {
	cmd := a.continueHistoryUndo(operation, kind, result)
	answer := operation.undo.answer
	if answer == nil {
		return cmd
	}
	operation.undo.answer = nil
	return tea.Batch(cmd, a.deliverWorkspaceQuery(*answer))
}

func (a *App) continueHistoryUndo(operation *historyOperation, kind string, result historyResult) tea.Cmd {
	work, outcome := operation.undo, result.undo
	work.request, work.finish, work.progress, work.conflicts = outcome.request, outcome.finish, outcome.progress, outcome.left
	if kind == "recover" {
		state := work.recovery
		current := a.undoOwnerCurrent(operation) && a.recoveryCurrent(state) && state.owner.popup == state.menu
		if result.err == nil {
			a.invalidateHistoryReadiness(operation)
			if !a.retireHistory(operation) {
				return nil
			}
			state.inspection = result.recovery.inspection
		}
		if current {
			state.failed = result.err != nil
			a.showHistoryRecovery(state)
		}
		if result.err != nil && a.undoReleasable(operation) {
			return a.releaseHistoryUndo(operation, kind)
		}
		if result.err != nil {
			a.noticeHistoryUndo(operation, "file recovery: "+result.err.Error()+" · /retry")
			return nil
		}
		return a.advanceHistory()
	}

	refused := result.err != nil && kind == "prepare" && work.request.selection.boundary != 0 && work.finish.count == 0
	if refused && !(errors.Is(result.err, errRestorationUnfinished) && a.undoReleasable(operation)) {
		if !a.retireHistory(operation) {
			return nil
		}

		place := a.undoPlace(operation)
		text := "no files restored" + place + ": " + result.err.Error()
		full := text
		if len(work.conflicts) > 0 {
			files := a.pathsShown(operation, work.conflicts)
			text = "no files restored" + place + " · cannot safely put back: "
			text, full = text+fewPaths(files), text+strings.Join(files, ", ")
		}
		a.noticeHistoryUndo(operation, text)
		a.refuseFork(operation, full)
		return a.advanceHistory()
	}
	if result.err != nil && a.undoReleasable(operation) {
		return a.releaseHistoryUndo(operation, kind)
	}
	if result.err != nil {
		if kind == "apply" {
			work.warning = result.err
		}
		text := "file " + work.name() + ": " + result.err.Error()
		if !errors.Is(result.err, errRestorationUnfinished) {
			text += " · settle it with /retry or /file-recovery"
		}
		a.noticeHistoryUndo(operation, text)
		return nil
	}
	if kind == "finish" || work.finish.count == 0 {
		a.invalidateHistoryReadiness(operation)
		if !a.retireHistory(operation) {
			return nil
		}
		cmd := a.continueFork(operation, a.publishHistoryUndo(operation, outcome))
		return tea.Batch(cmd, a.advanceHistory())
	}
	if err := undoRestoreRecords(*result.history, *work); err != nil {
		a.noticeHistoryUndo(operation, err.Error()+" · recover file history")
		return nil
	}

	if !a.restorationAuthorized(operation) {
		work.finish.abandon = true
	}
	if work.finish.abandon {
		return a.dispatchHistoryUndo(operation, "finish", result.history)
	}
	intent := result.history.Restore
	pending := false
	for _, record := range result.history.Records[work.finish.first-result.history.Low:] {
		if record.Status == "uncertain" || intent.Applying != 0 {
			if a.undoReleasable(operation) {
				return a.releaseHistoryUndo(operation, kind)
			}
			a.noticeHistoryUndo(operation, "file "+work.name()+" could not confirm a file · settle it with /file-recovery")
			return nil
		}
		pending = pending || record.Status == "pending"
	}
	if pending {
		work.started = true
		return a.dispatchHistoryUndo(operation, "apply", result.history)
	}
	return a.dispatchHistoryUndo(operation, "finish", result.history)
}

// undoReleasable reports an undo whose conversation is gone with no unsaved outcome.
func (a *App) undoReleasable(operation *historyOperation) bool {
	return !a.undoOwnerCurrent(operation) && operation.undo.progress == nil
}

// releaseHistoryUndo stops an undo after a failed step, then leaves what it saved to file recovery.
func (a *App) releaseHistoryUndo(operation *historyOperation, kind string) tea.Cmd {
	if kind == "apply" || kind == "resolve" {
		return a.retryHistoryUndo()
	}
	a.invalidateHistoryReadiness(operation)
	if !a.retireHistory(operation) {
		return nil
	}

	operation.undo.answers(nil, queryFailure{"unfinished", "stopped · check /file-recovery"})
	a.shown.notice = operation.undo.name() + " stopped · check /file-recovery"
	if place := a.undoPlace(operation); place != "" {
		a.shown.notice = operation.undo.name() + " stopped" + place + " · open it with /resume, then check /file-recovery"
	}
	return a.advanceHistory()
}

// undoPlace names the conversation whose files are meant when another one is on screen.
func (a *App) undoPlace(operation *historyOperation) string {
	shown := a.shown
	if shown.Session.ID == operation.root || shown.Session.Parent == operation.root {
		return ""
	}

	title := "untitled"
	if saved, err := operation.storage.Load(operation.root); err == nil {
		title = saved.Title
	}
	return fmt.Sprintf(" in %q", shown.Variables.Redact(operation.undo.values.Redact(title)))
}

// undoAudience is the conversation an outcome is told to: its own, or the one on screen once a restoration lost it.
func (a *App) undoAudience(operation *historyOperation) *conversation {
	if a.undoOwnerCurrent(operation) {
		return operation.owner
	}
	if operation.undo.name() != "undo" {
		return a.shown
	}
	return nil
}

// noticeHistoryUndo says what keeps the files from being put back.
func (a *App) noticeHistoryUndo(operation *historyOperation, text string) {
	operation.undo.answers(nil, queryFailure{"unfinished", a.Variables.Redact(operation.undo.values.Redact(text))})
	if audience := a.undoAudience(operation); audience != nil {
		audience.notice = audience.Variables.Redact(operation.undo.values.Redact(text))
	}
}

// pathsShown shortens paths for the user and hides private values in them.
func (a *App) pathsShown(operation *historyOperation, paths []string) []string {
	shown := make([]string, len(paths))
	for i, path := range paths {
		shown[i] = a.Variables.Redact(a.pathShown(operation.undo.values.Redact(path)))
	}
	return shown
}

// backShown is the files that were put back for a reader, with a word for those that are gone again.
func (a *App) backShown(operation *historyOperation, outcome *undoRestoreResult) []string {
	shown := a.pathsShown(operation, outcome.back)
	for i, path := range outcome.back {
		if slices.Contains(outcome.gone, path) {
			shown[i] += " (removed)"
		}
	}
	return shown
}

// fewPaths keeps a long list of files short enough for the status line.
func fewPaths(paths []string) string {
	if len(paths) <= 3 {
		return strings.Join(paths, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(paths[:2], ", "), len(paths)-2)
}

// outcome words what a restoration did to the listed files.
func (w *undoRestoreWork) outcome(place, back, left string, settled bool) string {
	text, rest := "files restored"+place+": "+back, " · changed again since: "
	if back == "" {
		text = "no files restored" + place
	}
	if w.finish.abandon {
		text, rest = "file "+w.name()+" stopped"+place, " · kept as is: "
		if settled {
			text = "file " + w.name() + " finished" + place
		}
		if back != "" {
			text += " · restored: " + back
		}
	}
	if left != "" {
		text += rest + left
	}
	return text
}

// publishHistoryUndo records the outcome in its own conversation; any other one is only shown it.
// it returns what the status line should say.
func (a *App) publishHistoryUndo(operation *historyOperation, outcome *undoRestoreResult) string {
	audience, work := a.undoAudience(operation), operation.undo
	if audience == nil {
		back, left := a.backShown(operation, outcome), a.pathsShown(operation, outcome.left)
		work.answers(nil, queryFailure{"cancelled", "the conversation went on · " + work.outcome("", fewPaths(back), fewPaths(left), outcome.settled)})
		return ""
	}
	current, place := a.undoOwnerCurrent(operation), a.undoPlace(operation)
	status := ""
	a.within(audience, func() tea.Cmd {
		back, left := a.backShown(operation, outcome), a.pathsShown(operation, outcome.left)
		full := work.outcome(place, strings.Join(back, ", "), strings.Join(left, ", "), outcome.settled)
		status = work.outcome(place, fewPaths(back), fewPaths(left), outcome.settled)
		nothing := len(back) == 0 && len(left) == 0
		if work.finish.abandon {
			work.answers(nil, queryFailure{"unfinished", full})
		} else {
			work.answers(map[string]any{"back": a.pathsShown(operation, outcome.back), "left": left}, nil)
		}
		switch {
		case work.finish.abandon && current:
			a.news(full, full, status)
		case work.finish.abandon:
			a.notice = status
		case nothing && work.name() == "restore":
			status = "no recorded file changes since that prompt" + place
			a.notice = status
		case nothing:
			a.notice = "no remaining captured file changes in the last recorded turn"
		case !current || len(back) == 0:
			a.notice = status
		case work.name() == "undo":
			full = "files were put back to what they held before the last turn that changed any. " + full
			a.news(full, full, status)
		default:
			a.news("the user put files back to an earlier state. "+full, "you put files back to an earlier state. "+full, status)
		}
		return nil
	})
	return status
}

// retryHistoryUndo reconciles saved outcomes before considering another authorized effect.
func (a *App) retryHistoryUndo() tea.Cmd {
	operation := a.historyWork
	if operation == nil || operation.undo == nil || operation.phase != nil {
		return nil
	}
	select {
	case <-a.done:
		return nil
	default:
	}
	work := operation.undo
	if work.recovery != nil {
		if a.undoOwnerCurrent(operation) && a.recoveryCurrent(work.recovery) && work.recovery.owner.popup == work.recovery.menu {
			a.loadingRecovery(work.recovery, "retrying file recovery")
		}
		return a.dispatchHistoryUndo(operation, "recover", nil)
	}
	if !a.undoOwnerCurrent(operation) {
		work.revoked, work.finish.abandon = true, true
	}
	kind := work.retry
	if work.progress != nil {
		kind = "reconcile"
	} else if kind == "resolve" {
		if work.revoked {
			kind = "finish"
		} else if !a.undoQuiescent() {
			return nil
		}
	} else if kind != "prepare" && kind != "finish" {
		kind = "inspect"
	}
	return a.dispatchHistoryUndo(operation, kind, nil)
}
