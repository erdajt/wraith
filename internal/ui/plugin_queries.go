package ui

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/runner"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/store"
)

type workspaceQueryState struct {
	runtime              *plugin.Runtime
	query                plugin.WorkspaceQuery
	cancel               context.CancelFunc
	context              context.Context
	cancelled, delivered bool
	job                  string
}

type workspaceQueryMsg struct {
	state *workspaceQueryState
	data  map[string]any
}

// startWorkspaceQuery captures immutable inputs and starts host reads outside the UI loop.
// a jobs query from a tool answered in place reads for the assistant, whatever the extension asked for:
// only the calling conversation's jobs, never output the user withheld, and private values as references.
func (a *App) startWorkspaceQuery(runtime *plugin.Runtime, query plugin.WorkspaceQuery) tea.Cmd {
	if runtime != a.plugins || !workspaceQueryLive(runtime, query) {
		runtime.DiscardScheduled([]string{query.ID})
		return nil
	}
	if a.pluginQueries == nil {
		a.pluginQueries = map[string]*workspaceQueryState{}
	}
	if a.workspaceScans == nil {
		a.workspaceScans = &workspaceScanStore{}
	}
	if _, exists := a.pluginQueries[query.ID]; exists {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), queryTime(query))
	state := &workspaceQueryState{runtime: runtime, query: query, cancel: cancel, context: ctx}
	if !a.queryRoom(query) {
		cancel()
		return a.deliverWorkspaceQuery(workspaceQueryMsg{state: state, data: workspaceQueryResult(query, nil, errors.New("workspace query capacity reached"))})
	}
	a.pluginQueries[query.ID] = state
	if query.Kind == askKind {
		return a.askModel(state)
	}
	input := workspaceQueryInput{
		query: query, runtime: runtime, scans: a.workspaceScans,
		store: a.Store, history: runner.History{Root: filepath.Join(a.Paths.Data, "commands")},
		session: session.Session{ID: a.Session.ID, Directory: a.Session.Directory}, directory: a.Directory,
	}
	if strings.HasPrefix(query.Kind, "sessions.") {
		input.session = a.Session.Clone()
	}
	if a.jobs != nil && strings.HasPrefix(query.Kind, "jobs.") {
		input.jobs = a.jobs.Snapshot()
		input.waiting = map[string]bool{}
		for _, job := range input.jobs {
			input.waiting[job.Record.ID] = a.waitsOn(job.Record.ID)
		}
	}
	if call := a.callOf(query); call != nil && strings.HasPrefix(query.Kind, "jobs.") {
		input.query.Options.Session, input.query.Options.Directory = call.session, ""
		input.assistant, input.variables = true, call.variables
	}
	if job := query.Kind == "jobs.get" || query.Kind == "jobs.output" || query.Kind == "jobs.stop"; job && input.query.Options.Session != "" {
		id, err := a.resolveJob(input.query.Options.Session, query.Options.ID)
		if err != nil {
			cancel()
			return a.deliverWorkspaceQuery(workspaceQueryMsg{state: state, data: workspaceQueryResult(query, nil, err)})
		}
		input.query.Options.ID = id
	}
	if query.Kind == "jobs.stop" && a.jobs != nil {
		input.manager, input.stopped = a.jobs, a.stopJob(input.query)
	}
	if query.Kind == "jobs.start" {
		id, err := a.startJob(query)
		state.job = id
		cancel()
		return a.deliverWorkspaceQuery(workspaceQueryMsg{state: state, data: workspaceQueryResult(query, map[string]any{"id": id}, err)})
	}
	if query.Kind == "jobs.forget" {
		err := a.forgetJob(plugin.PackageOf(query.Owner), query.Options.ID)
		cancel()
		return a.deliverWorkspaceQuery(workspaceQueryMsg{state: state, data: workspaceQueryResult(query, map[string]any{"id": query.Options.ID}, err)})
	}
	if query.Kind == "environment.list" {
		inventory, err := a.Variables.Inventory()
		if err != nil {
			cancel()
			return a.deliverWorkspaceQuery(workspaceQueryMsg{state: state, data: workspaceQueryResult(query, nil, err)})
		}
		var items any
		if err := json.Unmarshal([]byte(inventory), &items); err != nil {
			cancel()
			return a.deliverWorkspaceQuery(workspaceQueryMsg{state: state, data: workspaceQueryResult(query, nil, err)})
		}
		input.data = map[string]any{"items": items, "directory": a.Directory, "session": a.Session.ID, "scope": a.Config.Environment.Scope}
	}
	if query.Kind == "blocks.list" {
		input.data = map[string]any{"items": a.suggested()}
	}
	if query.Kind == "terminals.list" {
		input.data = map[string]any{"items": a.terminalItems()}
	}
	if query.Kind == "terminals.text" {
		shell := a.shells[query.Options.Buffer]
		if shell == nil {
			cancel()
			return a.deliverWorkspaceQuery(workspaceQueryMsg{state: state, data: workspaceQueryResult(query, nil, errors.New("that terminal is no longer open"))})
		}
		lines, whole, truncated := newestLines(clean(terminalText(shell.Screen)), terminalTextLimit)
		shell.Read = whole
		input.data = map[string]any{"buffer": query.Options.Buffer, "lines": lines, "truncated": truncated, "generation": shell.Restarts}
	}
	return func() tea.Msg {
		result, err := input.run(ctx)
		if err == nil {
			err = ctx.Err()
		}
		return workspaceQueryMsg{state: state, data: workspaceQueryResult(query, result, err)}
	}
}

// errWithheld refuses a read made for the assistant of output the user did not share.
var errWithheld = errors.New("output withheld by user")

// missing is a job a query named that the conversation it was named for does not have.
type missing string

func (m missing) Error() string        { return string(m) }
func (m missing) Is(target error) bool { return target == os.ErrNotExist }

// resolveJob names the job a conversation means by an id: a job id given whole or by its start, or the
// session id of a conversation it started, which stands for the job that conversation works for.
func (a *App) resolveJob(owner, id string) (string, error) {
	if c := a.background[id]; c != nil && c.job != "" && !c.ended && c.Session.Parent == owner {
		return c.job, nil
	}
	if len(id) == 24 {
		return id, nil
	}
	ids := map[string]bool{}
	if c := a.conversationOf(owner); c != nil {
		ids = c.Session.RunIDs()
	}
	if a.jobs != nil {
		for _, job := range a.jobs.Snapshot() {
			if job.Record.Session == owner {
				ids[job.Record.ID] = true
			}
		}
	}
	for _, record := range a.pendingRuns {
		if record.Session == owner {
			ids[record.ID] = true
		}
	}
	found := ""
	for candidate := range ids {
		if !strings.HasPrefix(candidate, id) {
			continue
		}
		if found != "" {
			return "", missing("several jobs of this conversation have an id starting with " + id + "; give more of the id")
		}
		found = candidate
	}
	if found == "" {
		return "", missing("no job of this conversation has an id starting with " + id)
	}
	return found, nil
}

// callOf finds the call to a tool answered in place that a query was made inside of.
func (a *App) callOf(query plugin.WorkspaceQuery) *toolCall {
	return a.callBy(query.Invocation)
}

// callBy finds the call a tool answers in an invocation.
func (a *App) callBy(invocation string) *toolCall {
	for _, c := range a.conversations() {
		if invocation != "" && c.made() != nil && c.made().invocation == invocation {
			return c.made()
		}
	}
	return nil
}

// stopJob asks a running job a query may reach to stop and reports whether it did. a stop asked for by a tool
// call that is answered in place is the assistant's; any other is the extension's own.
func (a *App) stopJob(query plugin.WorkspaceQuery) bool {
	cause := "extension"
	if a.callOf(query) != nil {
		cause = "model"
	}
	for _, job := range a.jobs.Snapshot() {
		r := job.Record
		if r.ID != query.Options.ID || !r.Finished.IsZero() {
			continue
		}
		if owner := query.Options.Session; owner != "" && r.Session != owner || owner == "" && r.Session != a.Session.ID && !store.SameDirectory(r.Directory, a.Directory) {
			return false
		}
		return a.jobs.Stop(r.ID, cause)
	}
	return false
}

// starting reports whether a package has yet to be told the id of a job it started. no event names the job before that.
func (a *App) starting(id string) bool {
	return slices.ContainsFunc(slices.Collect(maps.Values(a.pluginQueries)), func(s *workspaceQueryState) bool { return s.job == id })
}

// startJob starts a command for a package and returns its id. inside a call it runs with what the call was prepared
// with. nobody is asked: packages are code the user trusts, and a call has passed its gates before its tool runs.
func (a *App) startJob(query plugin.WorkspaceQuery) (string, error) {
	if a.jobs == nil || a.demo {
		return "", errors.New("no command is run here")
	}
	options, owner := query.Options, a.Session.ID
	var settings runSettings
	call := a.callOf(query)
	if call != nil {
		settings, owner = call.prepared.runSettings, call.session
	} else {
		var err error
		if settings, err = a.runSettings(); err != nil {
			return "", err
		}
	}
	command, err := settings.variables.Shell(options.Command)
	if err != nil {
		return "", err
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
	if len(kept) >= maxUnsettled {
		return "", fmt.Errorf("%d jobs of %s wait to be settled in this conversation", len(kept), name)
	}
	record := runner.Record{
		ID: session.ID(), Owner: name, Data: options.Data, Session: owner, Source: "package:" + name,
		Command: command, Title: session.Brief(options.Title, "", ""), Shell: cmp.Or(options.Shell, settings.shell),
		Directory: resolved(directory), Environment: environment,
		Background: true, Detached: true, ShareOutput: options.ShareOutput,
		CaptureLimit: a.Config.Execution.CaptureBytes, TailLimit: a.Config.Execution.TailBytes,
	}
	if call != nil {
		record.CallID, record.CallName, record.Generation, record.AgentRequested = call.request.ID, call.request.Name, call.generation, true
	}
	a.jobs.SetLimit(a.Config.Execution.MaxJobs)
	if err := a.jobs.Start(context.Background(), record, timeout); err != nil {
		return "", err
	}
	if call != nil {
		call.jobs = append(call.jobs, record.ID)
	}
	return record.ID, nil
}

// workspaceQueryResult limits detached callback payloads independently of source read budgets.
func workspaceQueryResult(query plugin.WorkspaceQuery, result any, err error) map[string]any {
	data := map[string]any{"id": query.ID, "kind": query.Kind, "ok": err == nil}
	if err == nil {
		encoded, encodeErr := json.Marshal(result)
		if encodeErr != nil {
			err = encodeErr
		} else if len(encoded) > 256<<10 {
			err = errors.New("workspace query result exceeds 256 kib; request a smaller page")
		} else {
			var detached any
			if decodeErr := json.Unmarshal(encoded, &detached); decodeErr != nil {
				err = decodeErr
			} else {
				data["result"] = detached
			}
		}
	}
	if err != nil {
		code := "io"
		var failed askFailure
		switch {
		case errors.As(err, &failed):
			code = failed.code
		case errors.Is(err, context.Canceled):
			code = "cancelled"
		case errors.Is(err, context.DeadlineExceeded):
			code = "deadline"
		case errors.Is(err, errWithheld):
			code = "withheld"
		case errors.Is(err, os.ErrNotExist):
			code = "not_found"
		case strings.Contains(err.Error(), "wrong_directory"):
			code = "wrong_directory"
		case strings.Contains(err.Error(), "stale") || strings.Contains(err.Error(), "changed; restart"):
			code = "stale_revision"
		case strings.Contains(err.Error(), "limit") || strings.Contains(err.Error(), "exceeds") || strings.Contains(err.Error(), "capacity"):
			code = "limit"
		}
		data["ok"] = false
		data["error"] = map[string]any{"code": code, "message": workspacePreview(err.Error(), 2048)}
	}
	return data
}

// deliverWorkspaceQuery preserves a completion through queue pressure and consumes its callback once.
func (a *App) deliverWorkspaceQuery(message workspaceQueryMsg) tea.Cmd {
	state := message.state
	if state.delivered {
		return nil
	}
	if state.cancelled {
		message.data = workspaceQueryResult(state.query, nil, context.Canceled)
	}
	if state.runtime != a.plugins || !workspaceQueryLive(state.runtime, state.query) {
		state.cancel()
		state.runtime.DiscardScheduled([]string{state.query.ID})
		if a.pluginQueries[state.query.ID] == state {
			delete(a.pluginQueries, state.query.ID)
		}
		return nil
	}
	channel, err := state.runtime.Submit(state.query.ID, "", a.pluginSnapshot("", "", message.data), a.Config)
	if errors.Is(err, plugin.ErrQueueFull) {
		return tea.Tick(10*time.Millisecond, func(time.Time) tea.Msg { return message })
	}
	state.delivered = true
	state.cancel()
	if a.pluginQueries[state.query.ID] == state {
		delete(a.pluginQueries, state.query.ID)
	}
	if err != nil {
		state.runtime.DiscardScheduled([]string{state.query.ID})
		a.notice = "lua workspace query: " + err.Error()
		return nil
	}
	pending := pluginResultMsg{Runtime: state.runtime, Owner: a.keyOwner(), Draft: a.Prompt.String(), Digest: configDigest(a.Config), Target: a.pluginTarget(), Keys: keymapDigest(a.Config), LeaseOwner: state.query.Owner, Lease: state.query.Lease}
	return func() tea.Msg {
		select {
		case pending.Result = <-channel:
			return pending
		case <-a.done:
			return nil
		}
	}
}

// cancelWorkspaceQuery closes owned reads and their unconsumed scan continuations.
func (a *App) cancelWorkspaceQuery(runtime *plugin.Runtime, owner, lease, id string) {
	if a.workspaceScans != nil {
		a.workspaceScans.cancel(runtime, owner, lease, id)
	}
	if state := a.pluginQueries[id]; state != nil && state.runtime == runtime && state.query.Owner == owner && state.query.Lease == lease {
		state.cancelled = true
		state.cancel()
	}
}

// reconcileWorkspaceQueries discards dead owners without invoking Lua cleanup from workers.
func (a *App) reconcileWorkspaceQueries(closeAll bool) {
	for id, state := range a.pluginQueries {
		if closeAll || state.runtime != a.plugins || !workspaceQueryLive(state.runtime, state.query) {
			state.cancel()
			state.runtime.DiscardScheduled([]string{id})
			delete(a.pluginQueries, id)
		}
	}
	if a.workspaceScans != nil {
		a.workspaceScans.reconcile(a.plugins, closeAll)
	}
}

// workspaceQueryLive keeps provider-owned queries inside their invocation lifetime.
func workspaceQueryLive(runtime *plugin.Runtime, query plugin.WorkspaceQuery) bool {
	return runtime.Surfaces().OwnerValid(query.Owner, query.Lease) && (query.Invocation == "" || runtime.InvocationValid(query.Invocation))
}
