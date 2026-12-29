package ui

import (
	"cmp"
	"context"
	"errors"
	"reflect"
	"slices"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/judge"
	"github.com/erdajt/wraith/internal/runner"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/store"
	"github.com/erdajt/wraith/internal/variables"
)

type commandCaptureReceipt struct {
	storage  store.Store
	identity captureIdentity
	values   variables.Snapshot
	owner    *conversation
}

// commandCaptureWork is one command whose named outputs are kept, from before it starts until they are observed. what it
// is for says whether it is still wanted, takes it over once it runs, and hears why it did not start and whether it was
// still wanted then, each within the conversation that asked.
type commandCaptureWork struct {
	record               runner.Record
	timeout              time.Duration
	values               variables.Snapshot
	wanted               func() bool
	started              func() tea.Cmd
	unstarted            func(wanted bool, failure error) tea.Cmd
	group                uint64
	identity             captureIdentity
	maxBytes, maxRecords int
	revoked              bool
	failure              error
	observation          *commandObservation
	job                  *runner.Job
	receipt              *commandCaptureReceipt
}

// startCapturedCommand handles named outputs without changing the ordinary zero-output launch.
func (a *App) startCapturedCommand(p proposal, maxBytes, maxRecords int) (tea.Cmd, bool) {
	if len(judge.Writes(p.Resolved)) == 0 {
		return nil, false
	}
	if a.historyWork != nil || a.admission != nil || a.busy {
		return nil, true
	}
	if !p.prepared || p.Extension != nil || p.launch.Session != a.Session.ID || p.launch.Generation != a.generation {
		a.notice = "command approval no longer belongs to this turn"
		return nil, true
	}
	select {
	case <-a.done:
		return nil, true
	default:
	}

	p.launch.Environment = slices.Clone(p.launch.Environment)
	p.launch.Command, p.launch.Source = p.Resolved, p.Source
	if p.HideOutput {
		p.launch.OutputHidden, p.launch.ShareOutput = true, false
	}
	a.proposal, a.popup = &p, nil
	approved, runtime, digest, hooks := p, a.plugins, configDigest(a.Config), a.commandHooks()
	approved.launch.Environment = slices.Clone(p.launch.Environment)
	return a.captureCommand(&commandCaptureWork{
		record: approved.launch, timeout: p.timeout, values: p.Variables, maxBytes: maxBytes, maxRecords: maxRecords,
		wanted: func() bool {
			return a.proposal == &p && p.stands(approved) && a.generation == approved.launch.Generation && approved.Variables.Equal(a.Variables) &&
				runtime == a.plugins && digest == configDigest(a.Config) && hooks == a.commandHooks()
		},
		started: func() tea.Cmd {
			a.proposal = nil
			return a.acceptJob(approved.launch, approved.unasked())
		},
		unstarted: func(wanted bool, failure error) tea.Cmd { return a.approvalUnstarted(approved, &p, wanted, failure) },
	}), true
}

// stands reports whether an approved request is still the one that was approved.
func (p *proposal) stands(approved proposal) bool {
	return p.prepared && !p.policyEdited && p.Resolved == approved.Resolved && p.Source == approved.Source && p.Continue == approved.Continue &&
		p.HideOutput == approved.HideOutput && p.Background == approved.Background && p.timeout == approved.timeout &&
		p.Variables.Equal(approved.Variables) && reflect.DeepEqual(p.launch, approved.launch)
}

// approvalUnstarted tells of an approved command that did not start. a command of the user's own is asked about again, and
// only a later approval gives it a new launch identity.
func (a *App) approvalUnstarted(p proposal, source *proposal, wanted bool, failure error) tea.Cmd {
	same := a.Session.ID == p.launch.Session && a.generation == p.launch.Generation
	switch {
	case wanted && p.Continue:
		return a.unstarted(p, failure.Error())
	case wanted:
		p.launch.ID = session.ID()
		cmd := a.showApproval(p)
		a.notice = "command did not start: " + a.Variables.Redact(failure.Error())
		return cmd
	case same && a.proposal == source && p.Continue:
		return a.unstarted(p, "the settings changed before it ran")
	case same && a.proposal == source:
		a.turnDown("the command did not run because its approval changed.", "command approval changed; nothing ran", "command approval changed · nothing ran")
		a.popup = nil
	case same && a.agentStopped && p.Continue:
		a.Session.Answer(p.answers, session.Message{Role: "notice", Content: "the command did not run: the turn was stopped first.", Shown: "the command did not run: the turn was stopped first"})
		a.persist(a.notice)
	}
	return nil
}

// captureCommand reserves the files a command names, then starts it.
func (a *App) captureCommand(work *commandCaptureWork) tea.Cmd {
	operation := a.newHistoryOperation()
	work.group = a.captureGroup(operation.root)
	operation.command = work
	a.historyWork = operation
	return a.dispatchCapturedCommand(operation, "prepare", nil)
}

func (a *App) capturedCommandCurrent(operation *historyOperation) bool {
	work := operation.command
	if work.revoked || a.Store != operation.storage || !slices.Contains(a.conversations(), operation.owner) {
		return false
	}
	select {
	case <-a.done:
		return false
	default:
	}
	current := false
	a.within(operation.owner, func() tea.Cmd {
		root := cmp.Or(a.Session.Parent, a.Session.ID)
		current = root == operation.root && a.Session.ID == work.record.Session && work.wanted()
		return nil
	})
	return current
}

// dispatchCapturedCommand never waits for actor authorization while owning decoded history.
func (a *App) dispatchCapturedCommand(operation *historyOperation, kind string, history *session.FileHistory) tea.Cmd {
	ctx, cancel := context.WithCancel(context.Background())
	phase := &historyPhase{kind: kind, cancel: cancel, result: make(chan historyResult, 1)}
	operation.phase = phase
	work := *operation.command
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		result := historyResult{command: work.observation}
		if history == nil {
			var loaded session.FileHistory
			if kind == "prepare" {
				loaded, result.prompt = loadHistoryRoot(ctx, operation)
				result.err = result.prompt.err
			} else {
				loaded, result.err = operation.storage.FileHistoryContext(ctx, operation.root)
			}
			history = &loaded
		}
		if result.err == nil {
			switch kind {
			case "prepare":
				result.identity, result.err = prepareCommandHistory(ctx, operation, work, history)
			case "guard":
				result.err = ctx.Err()
				if result.err == nil {
					result.err = guardCapturedCommand(*history, work.identity, work.record)
				}
			case "observe":
				var observed commandObservation
				observed, result.err = observeCapturedCommand(*history, work.identity, true, work.receipt.values)
				if result.err == nil {
					result.command = &observed
					result.err = saveCaptureProgress(operation.storage, history, observed.progress)
				}
			case "reconcile":
				result.err = saveCaptureProgress(operation.storage, history, work.observation.progress)
			}
		}
		if kind == "prepare" && result.err == nil || kind == "guard" {
			result.history = history
		}
		phase.result <- result
		a.post(historyReadyMsg{operation: operation, phase: phase})
	}()
	return a.next()
}

func prepareCommandHistory(ctx context.Context, operation *historyOperation, work commandCaptureWork, history *session.FileHistory) (captureIdentity, error) {
	identity := work.identity
	record := work.record
	found := slices.ContainsFunc(history.Records, func(capture session.FileCapture) bool { return capture.Action == record.ID })
	if found {
		if _, err := capturedCommandRecords(*history, identity, record); err != nil {
			return identity, err
		}
	} else {
		if work.revoked {
			return captureIdentity{}, nil
		}
		candidate, reserved, err := prepareCapturedCommand(ctx, *history, record, work.group, work.maxBytes, work.maxRecords)
		if err != nil {
			return identity, err
		}
		if identity.count != 0 && identity != reserved {
			return identity, errors.New("command capture reservation moved during retry")
		}
		*history, identity = candidate, reserved
	}
	return identity, operation.storage.SaveFileHistory(*history)
}

func (a *App) finishCapturedCommand(operation *historyOperation, kind string, result historyResult) tea.Cmd {
	work := operation.command
	if result.identity.count != 0 {
		work.identity = result.identity
	}
	if result.command != nil {
		work.observation = result.command
	}
	if kind == "guard" && result.err != nil {
		work.failure = result.err
		return a.cancelCapturedCommand(operation, result.history)
	}
	if result.err != nil {
		if work.job == nil && work.identity.count == 0 {
			work.failure = result.err
			return a.completeCapturedCommand(operation)
		}
		a.noticeCapturedCommand(operation, "command file history: "+result.err.Error()+" · retry file history before continuing")
		return nil
	}

	switch kind {
	case "prepare", "guard":
		if kind == "prepare" && result.identity.count == 0 {
			work.revoked, work.failure = true, context.Canceled
			return a.completeCapturedCommand(operation)
		}
		if !a.capturedCommandCurrent(operation) {
			work.revoked, work.failure = true, context.Canceled
			return a.cancelCapturedCommand(operation, result.history)
		}
		if kind == "prepare" {
			var err error
			a.within(operation.owner, func() tea.Cmd { err = a.referenceCaptureRoot(result.prompt); return nil })
			if err != nil {
				a.noticeCapturedCommand(operation, "command file history reference: "+err.Error()+" · retry file history before continuing")
				return nil
			}
			return a.dispatchCapturedCommand(operation, "guard", result.history)
		}

		receipt := &commandCaptureReceipt{storage: operation.storage, identity: work.identity, values: work.values, owner: operation.owner}
		if a.capturedJobs == nil {
			a.capturedJobs = map[string]*commandCaptureReceipt{}
		}
		a.capturedJobs[work.identity.action] = receipt
		a.jobs.SetLimit(a.Config.Execution.MaxJobs)
		if err := a.jobs.Start(context.Background(), work.record, work.timeout); err != nil {
			work.failure = err
			return a.cancelCapturedCommand(operation, result.history)
		}
		result.history = nil
		if !a.retireHistory(operation) {
			return nil
		}
		return tea.Batch(a.within(operation.owner, work.started), a.advanceHistory())
	default:
		return a.completeCapturedCommand(operation)
	}
}

func (a *App) completeCapturedCommand(operation *historyOperation) tea.Cmd {
	if operation.command.identity.count > 0 {
		a.invalidateHistoryReadiness(operation)
	}
	if !a.retireHistory(operation) {
		return nil
	}
	var cmd tea.Cmd
	if operation.command.job != nil {
		cmd = a.publishCapturedJob(operation)
	} else {
		cmd = a.finishUnstartedCommand(operation)
	}
	return tea.Batch(cmd, a.advanceHistory())
}

func (a *App) noticeCapturedCommand(operation *historyOperation, text string) {
	work := operation.command
	if !slices.Contains(a.conversations(), operation.owner) || operation.owner.Session.ID != work.identity.writer {
		return
	}
	values := work.values
	if work.receipt != nil {
		values = work.receipt.values
	}
	operation.owner.notice = operation.owner.Variables.Redact(values.Redact(text))
}

func (a *App) cancelCapturedCommand(operation *historyOperation, history *session.FileHistory) tea.Cmd {
	work := operation.command
	outcomes := make([]captureOutcome, work.identity.count)
	for i := range outcomes {
		outcomes[i].status = "cancelled"
	}
	work.observation = &commandObservation{progress: captureProgress{identity: work.identity, outcomes: outcomes}}
	return a.dispatchCapturedCommand(operation, "reconcile", history)
}

// finishUnstartedCommand releases a command that never ran and lets its owner tell of it.
func (a *App) finishUnstartedCommand(operation *historyOperation) tea.Cmd {
	work := operation.command
	delete(a.capturedJobs, work.identity.action)
	wanted := a.capturedCommandCurrent(operation)
	if !slices.Contains(a.conversations(), operation.owner) {
		return nil
	}
	return a.within(operation.owner, func() tea.Cmd { return work.unstarted(wanted, work.failure) })
}

// retryCapturedCommand never retries launch after a known no-start or terminal observation.
func (a *App) retryCapturedCommand() tea.Cmd {
	operation := a.historyWork
	if operation == nil || operation.command == nil || operation.phase != nil {
		return nil
	}
	select {
	case <-a.done:
		return nil
	default:
	}
	kind := "prepare"
	if operation.command.observation != nil {
		kind = "reconcile"
	} else if operation.command.job != nil {
		kind = "observe"
	} else if !a.capturedCommandCurrent(operation) {
		operation.command.revoked = true
	}
	return a.dispatchCapturedCommand(operation, kind, nil)
}
