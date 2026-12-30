package ui

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/config"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/runner"
	"github.com/erdajt/wraith/internal/session"
)

// waitingJob is a job of a package that waits for other work on files. what it names is kept before it starts.
type waitingJob struct {
	owner *conversation
	work  *commandCaptureWork
	begin func() tea.Cmd
}

// startJob starts a command for a package and answers with its id. a job that names the files it writes starts once
// they are kept.
func (a *App) startJob(state *workspaceQueryState) tea.Cmd {
	query, call := state.query, a.callOf(state.query)
	work, err := a.jobWork(query, call)
	if start, asked := state.runtime.InvocationStart(query.Invocation); err == nil && asked == nil && start.Binding.Kind == "tool" && start.Binding.Method == "prepare" {
		err = errors.New("a tool starts commands when it runs: its call may still be refused while it prepares")
	}
	started := func() tea.Cmd {
		if state.job = work.record.ID; call != nil {
			call.jobs = append(call.jobs, state.job)
		}
		return a.deliverWorkspaceQuery(workspaceQueryMsg{state: state, data: workspaceQueryResult(query, map[string]any{"id": state.job, "share_output": work.record.ShareOutput}, nil)})
	}
	refused := func(failure error) tea.Cmd {
		return a.deliverWorkspaceQuery(workspaceQueryMsg{state: state, data: workspaceQueryResult(query, nil, failure)})
	}
	if err != nil {
		return refused(errors.New(a.Variables.Redact(err.Error())))
	}

	begin := func() tea.Cmd {
		if err := a.mayStart(call); err != nil {
			return refused(err)
		}
		a.jobs.SetLimit(a.Config.Execution.MaxJobs)
		if err := a.jobs.Start(context.Background(), work.record, work.timeout); err != nil {
			return refused(errors.New(a.Variables.Redact(err.Error())))
		}
		if query.Options.Own {
			a.ownStarted(work.record)
		}
		return started()
	}
	if len(work.record.Writes) == 0 && (!query.Options.Own || a.historyWork == nil) {
		return begin()
	}
	work.wanted = func() bool {
		return a.mayStart(call) == nil && a.Session.ID == work.record.Session && a.pluginQueries[query.ID] == state && !state.cancelled && state.runtime == a.plugins && workspaceQueryLive(state.runtime, query)
	}
	work.started = started
	work.unstarted = func(wanted bool, failure error) tea.Cmd {
		if !wanted {
			if err := a.mayStart(call); err != nil {
				return refused(err)
			}
			return refused(fmt.Errorf("the conversation went on before the job could start: %w", context.Canceled))
		}
		return refused(errors.New(work.values.Redact(failure.Error())))
	}
	owner := a.conversation
	if call != nil {
		owner = call.owner
	}
	waiting := waitingJob{owner: owner, work: work}
	if query.Options.Own {
		waiting.begin = begin
		a.notice = "your command starts once wraith is done with your files"
	}
	a.waitingJobs = append(a.waitingJobs, waiting)
	return a.advanceHistory()
}

// ownStarted names a command of the user's own that started, and lets the assistant wait for it where it is given the
// output.
func (a *App) ownStarted(record runner.Record) {
	record.Status = "starting"
	a.activeRun = record
	a.notice = "command running · " + shortID(record.ID)
	if record.ShareOutput {
		a.agentStopped = false
		a.progressed()
	}
}

// mayStart reports why a job of a call must not start any more: a new prompt takes the place of its turn, or what
// allowed the call no longer does.
func (a *App) mayStart(call *toolCall) (err error) {
	if call == nil {
		return nil
	}
	a.within(call.owner, func() tea.Cmd {
		if a.admission != nil {
			err = fmt.Errorf("the conversation went on before the job could start: %w", context.Canceled)
		} else if a.made() != call || !a.permitted(a.taken()) {
			err = errors.New("the checks changed before the command started")
		}
		return nil
	})
	return err
}

// startWaitingJob keeps the files of the job that has waited longest and starts it. it waits for no prompt: a prompt
// may be waiting for the call that starts the job.
func (a *App) startWaitingJob() tea.Cmd {
	var cmds []tea.Cmd
	for a.historyWork == nil && len(a.waitingJobs) > 0 {
		next := a.waitingJobs[0]
		a.waitingJobs = a.waitingJobs[1:]
		cmds = append(cmds, a.within(next.owner, func() tea.Cmd {
			if !slices.Contains(a.conversations(), next.owner) || !next.work.wanted() {
				return next.work.unstarted(false, nil)
			}
			if next.begin != nil {
				return next.begin()
			}
			return a.captureCommand(next.work)
		}))
	}
	return tea.Batch(cmds...)
}

// observed reports whether nothing is still to be found out about the files an ended job wrote: until then its package
// hears of it as one that runs.
func (a *App) observed(r runner.Record) bool {
	if a.capturedJobs[r.ID] != nil {
		return false
	}
	ready := true
	a.within(a.conversationOf(r.Session), func() tea.Cmd {
		ready = a.recoveredRunReady(r.ID)
		return nil
	})
	return ready
}

// jobWork is what a package starts. inside a call it runs with what the call was prepared with. nobody is asked:
// packages are code the user trusts, and a call has passed its gates before its tool runs.
func (a *App) jobWork(query plugin.WorkspaceQuery, call *toolCall) (*commandCaptureWork, error) {
	if a.jobs == nil || a.demo {
		return nil, errors.New("no command is run here")
	}
	options, owner := query.Options, a.Session.ID
	if options.Own && query.Invocation != "" {
		return nil, errors.New("inside a call no command is the user's own")
	}
	var settings runSettings
	if call != nil {
		settings, owner = call.prepared.runSettings, call.session
	} else {
		var err error
		if settings, err = a.runSettings(); err != nil {
			return nil, err
		}
	}
	command, err := settings.variables.Shell(options.Command)
	if err != nil {
		return nil, err
	}

	environment := slices.Clone(settings.environment)
	for _, name := range slices.Sorted(maps.Keys(options.Environment)) {
		environment = append(environment, name+"="+options.Environment[name])
	}
	directory := cmp.Or(options.Directory, settings.directory)
	if !filepath.IsAbs(directory) {
		directory = filepath.Join(settings.directory, directory)
	}
	timeout := settings.timeout
	if options.TimeoutMS > 0 {
		timeout = time.Duration(options.TimeoutMS) * time.Millisecond
	}
	name := plugin.PackageOf(query.Owner)
	kept := a.unsettled()
	for _, job := range a.jobs.Snapshot() {
		if job.Record.Finished.IsZero() {
			kept = append(kept, job.Record)
		}
	}
	kept = slices.DeleteFunc(kept, func(r runner.Record) bool { return r.Owner != name || r.Session != owner })
	if len(kept) >= maxUnsettled && !options.Own {
		return nil, fmt.Errorf("%d jobs of %s wait to be settled in this conversation", len(kept), name)
	}
	record := runner.Record{
		ID: session.ID(), Owner: name, Data: options.Data, Session: owner, Source: "package:" + name,
		Command: command, Title: session.Brief(a.Variables.Redact(options.Title), "", ""), Shell: cmp.Or(options.Shell, settings.shell),
		Directory: config.Resolved(directory), Environment: environment,
		Background: true, Detached: true, ShareOutput: options.ShareOutput,
		CaptureLimit: a.Config.Execution.CaptureBytes, TailLimit: a.Config.Execution.TailBytes,
	}
	if options.Own {
		record.Owner, record.Detached, record.Generation, record.ShareOutput = "", false, a.turn(), a.sharesOwn()
	}
	if call != nil {
		record.CallID, record.CallName, record.Generation, record.AgentRequested = call.request.ID, call.request.Name, call.generation, true
		record.OutputHidden, record.ShareOutput = call.hidden, record.ShareOutput && !call.hidden
	}
	work := &commandCaptureWork{
		timeout: timeout, values: settings.variables,
		maxBytes: a.Config.Execution.FileHistoryBytes, maxRecords: a.Config.Execution.FileHistoryRecords,
	}
	if len(options.Writes) > 0 {
		for _, path := range options.Writes {
			if _, err := settings.variables.Validate(path, true); err != nil {
				return nil, err
			}
			path, _ = settings.variables.Expand(path)
			record.Writes = append(record.Writes, path)
		}
		if record.Writes, err = capturedCommandPaths(record); err != nil {
			return nil, err
		}
		record.Generation = cmp.Or(record.Generation, a.generation, session.ID())
	}
	work.record = record
	return work, nil
}
