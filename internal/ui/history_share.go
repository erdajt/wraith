package ui

import (
	"context"
	"errors"
	"os"
	"reflect"
	"slices"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/runner"
	"github.com/erdajt/wraith/internal/store"
)

type historyShare struct {
	rootOwner          *conversation
	owner, source      *conversation
	session, reference string
	storage            store.Store
	history            runner.History
	record             runner.Record
	root               string
	live, required     bool
	unsaved, failed    bool
}

type shareInspection struct {
	record                 runner.Record
	recordInfo, sourceInfo os.FileInfo
	rootInfo               os.FileInfo
	root                   string
	blocked                bool
}

// shareForPackage gives the assistant of the conversation on screen the output of an ended job because the user asked a
// package for it. the notice says how that went: it can wait for a reply or for file history.
func (a *App) shareForPackage(query plugin.WorkspaceQuery) (status string, cmd tea.Cmd, err error) {
	if query.Invocation != "" {
		return "", nil, queryFailure{"refused", "only the user shares an output, not a call"}
	}
	record, err := a.jobRecord(query.Options.ID)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil, missing("no job has this id")
	}
	if err != nil {
		return "", nil, err
	}
	if record.Finished.IsZero() {
		return "", nil, queryFailure{"running", "wait for the command to finish before sharing"}
	}
	cmd = a.within(a.shown, func() tea.Cmd {
		if status = "known"; a.canShareRun(record) {
			status = "sharing"
		}
		cmd := a.shareRun(record)
		if status == "sharing" && (a.sharing == nil || a.sharing.record.ID != record.ID) {
			status, err = "", queryFailure{"busy", a.notice}
		}
		return cmd
	})
	return status, cmd, err
}

// shareRun binds an explicit grant before deferral or asynchronous source inspection.
func (a *App) shareRun(record runner.Record) tea.Cmd {
	if record.Finished.IsZero() {
		a.notice = "wait for the command to finish before sharing"
		return nil
	}
	if !a.canShareRun(record) {
		a.notice = "this command output is already shared with this chat"
		return nil
	}
	cmd := a.advanceHistory()
	if a.historyWork != nil || a.capturedJobs[record.ID] != nil {
		a.notice = "sharing waits for file history · try again when it settles"
		return cmd
	}

	state := &historyShare{owner: a.conversation, session: a.Session.ID, storage: a.Store, history: a.history(), record: record}
	state.record.Environment = nil
	state.source = a.conversationOf(record.Session)
	if state.source != nil {
		a.within(state.source, func() tea.Cmd {
			operation := a.newHistoryOperation()
			state.root, state.live, state.required = operation.root, operation.live, operation.required
			state.reference = a.Session.FileHistory
			state.rootOwner = a.conversationOf(operation.root)
			return nil
		})
	}
	for _, job := range a.jobs.Snapshot() {
		if job.Record.ID == record.ID && job.Err != nil && sameShareRecord(job.Record, record) {
			state.unsaved = true
		}
	}
	a.sharing = state
	if a.busy {
		return a.later("share "+record.ID, "sharing the output", true, func() tea.Cmd { return a.readSharedHistory(state) })
	}
	return a.readSharedHistory(state)
}

func (a *App) shareCurrent(state *historyShare) bool {
	if state == nil || !slices.Contains(a.conversations(), state.owner) || state.owner.sharing != state || state.owner.Session.ID != state.session || state.storage != a.Store || state.history != a.history() {
		return false
	}
	if state.source == nil {
		return a.conversationOf(state.record.Session) == nil
	}
	if a.conversationOf(state.root) != state.rootOwner || !slices.Contains(a.conversations(), state.source) || state.source.Session.ID != state.record.Session || state.source.Session.FileHistory != state.reference {
		return false
	}
	current := false
	a.within(state.source, func() tea.Cmd {
		operation := a.newHistoryOperation()
		current = operation.root == state.root && operation.live == state.live && operation.required == state.required
		return nil
	})
	return current
}

func (a *App) discardShare(state *historyShare) {
	if state == nil || state.owner.sharing != state {
		return
	}
	state.owner.sharing = nil
	if slices.Contains(a.conversations(), state.owner) && state.owner.Session.ID == state.session {
		state.owner.notice = "sharing source changed · reopen /history and share again"
	}
}

func (a *App) readSharedHistory(state *historyShare) tea.Cmd {
	if !a.shareCurrent(state) {
		a.discardShare(state)
		return nil
	}
	cmd := a.advanceHistory()
	if a.historyWork != nil || a.capturedJobs[state.record.ID] != nil {
		state.failed = true
		state.owner.notice = "sharing waits for file history · /retry when it settles"
		return cmd
	}
	select {
	case <-a.done:
		return nil
	default:
	}

	operation := &historyOperation{owner: state.owner, storage: state.storage, root: state.root, live: state.live, required: state.required, sharing: state}
	ctx, cancel := context.WithCancel(context.Background())
	phase := &historyPhase{cancel: cancel, result: make(chan historyResult, 1)}
	operation.phase, a.historyWork, state.failed = phase, operation, false
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		inspection, err := inspectSharedHistory(ctx, operation)
		phase.result <- historyResult{sharing: &inspection, err: err}
		a.post(historyReadyMsg{operation: operation, phase: phase})
	}()
	return a.next()
}

// inspectSharedHistory verifies the original authority without saving permission or retaining file images.
func inspectSharedHistory(ctx context.Context, operation *historyOperation) (shareInspection, error) {
	state := operation.sharing
	result := shareInspection{root: operation.root}
	info, err := state.history.RecordInfo(state.record.ID)
	if errors.Is(err, os.ErrNotExist) && state.unsaved {
		result.record = state.record
	} else {
		if err != nil {
			return result, err
		}
		record, err := state.history.LoadBounded(ctx, state.record.ID, runner.MaxOutputLimit*6+8<<20)
		if err != nil {
			return result, err
		}
		current, err := state.history.RecordInfo(record.ID)
		if err != nil || !sameSessionFile(info, current) || !sameShareRecord(state.record, record) {
			return result, errors.New("command changed during sharing inspection")
		}
		result.record, result.recordInfo = record, info
	}

	request := *operation
	if state.source == nil {
		before, err := state.storage.SessionInfo(state.record.Session)
		if err != nil {
			return result, err
		}
		source, err := state.storage.LoadContext(ctx, state.record.Session)
		if err != nil {
			return result, err
		}
		after, err := state.storage.SessionInfo(state.record.Session)
		if err != nil || !sameSessionFile(before, after) {
			return result, errors.New("source conversation changed during sharing inspection")
		}
		request.root, request.required = source.Parent, source.FileHistory != ""
		if request.root == "" {
			request.root = source.ID
		}
		result.root, result.sourceInfo = request.root, before
	}
	history, read := readHistoryRoot(ctx, &request)
	if read.err != nil {
		return result, read.err
	}
	available, err := inspectHistoryAvailability(history)
	result.rootInfo = read.source
	result.blocked = available.restore || slices.Contains(available.commands, state.record.ID)
	return result, err
}

// sameShareRecord ignores only explicit permission grants and execution-only environment values.
func sameShareRecord(before, after runner.Record) bool {
	before.Environment, after.Environment = nil, nil
	before.ShareOutput, after.ShareOutput, before.OutputHidden, after.OutputHidden = false, false, false, false
	before.Started, after.Started = before.Started.UTC(), after.Started.UTC()
	before.Finished, after.Finished = before.Finished.UTC(), after.Finished.UTC()
	return reflect.DeepEqual(before, after)
}

func (a *App) finishHistoryShare(operation *historyOperation, result historyResult) tea.Cmd {
	if !a.retireHistory(operation) {
		return nil
	}
	state := operation.sharing
	if !a.shareCurrent(state) {
		a.discardShare(state)
		return a.advanceHistory()
	}
	return a.within(state.owner, func() tea.Cmd {
		inspection := result.sharing
		if result.err != nil {
			state.failed = true
			a.notice = "sharing needs the original command and file history · /retry or open its conversation"
			return a.advanceHistory()
		}
		if !a.sharedSourceCurrent(state, *inspection) {
			a.sharing = nil
			a.notice = "sharing source changed · reopen /history and share again"
			return a.advanceHistory()
		}
		if inspection.blocked {
			state.failed = true
			a.notice = "sharing waits for file recovery · open conversation " + state.record.Session[:min(8, len(state.record.Session))] + " and use /file-recovery"
			return a.advanceHistory()
		}

		a.sharing = nil
		return tea.Batch(a.publishSharedRun(inspection.record), a.advanceHistory())
	})
}

func (a *App) sharedSourceCurrent(state *historyShare, inspection shareInspection) bool {
	for _, source := range []struct {
		id   string
		info os.FileInfo
	}{{state.record.Session, inspection.sourceInfo}, {inspection.root, inspection.rootInfo}} {
		if source.info != nil {
			current, err := state.storage.SessionInfo(source.id)
			if err != nil || !sameSessionFile(source.info, current) {
				return false
			}
		}
	}
	current, err := state.history.RecordInfo(state.record.ID)
	if inspection.recordInfo != nil {
		if err != nil || !sameSessionFile(inspection.recordInfo, current) {
			return false
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return false
	}
	managed := false
	for _, job := range a.jobs.Snapshot() {
		if job.Record.ID == state.record.ID {
			if !sameShareRecord(job.Record, inspection.record) {
				return false
			}
			managed = true
		}
	}
	return inspection.recordInfo != nil || managed
}
