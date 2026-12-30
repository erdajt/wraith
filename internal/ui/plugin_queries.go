package ui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/editor"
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
	file  *editor.File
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
	ctx, cancel := queryContext(query)
	state := &workspaceQueryState{runtime: runtime, query: query, cancel: cancel, context: ctx}
	if !a.queryRoom(query) {
		cancel()
		return a.deliverWorkspaceQuery(workspaceQueryMsg{state: state, data: workspaceQueryResult(query, nil, queryFailure{"busy", "workspace query capacity reached"})})
	}
	a.pluginQueries[query.ID] = state
	if query.Kind == askKind {
		return a.askModel(state)
	}
	if query.Kind == editKind {
		return a.startEdit(state)
	}
	if query.Kind == pasteKind {
		return a.startPaste(state)
	}
	if query.Kind == createKind || query.Kind == sendKind || query.Kind == stopKind {
		return a.runConversations(state)
	}
	if query.Kind == tellKind {
		return a.startTelling(state)
	}
	if query.Kind == restoreKind {
		return a.startRestore(state)
	}
	if query.Kind == "sessions.words" {
		words, err := a.wordsFor(query)
		cancel()
		return a.deliverWorkspaceQuery(workspaceQueryMsg{state: state, data: workspaceQueryResult(query, words, err)})
	}
	if query.Kind == "standins.fill" {
		filled, err := a.filledIn(query)
		cancel()
		return a.deliverWorkspaceQuery(workspaceQueryMsg{state: state, data: workspaceQueryResult(query, filled, err)})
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
		input.query.Options.Session, input.query.Options.Directory, input.query.Options.All = call.session, "", false
		input.assistant, input.variables = true, call.variables
	} else if query.Options.Shared && query.Kind != "terminals.text" {
		owner := a.conversationOf(query.Options.Session)
		if owner == nil {
			cancel()
			return a.deliverWorkspaceQuery(workspaceQueryMsg{state: state, data: workspaceQueryResult(query, nil, missing("that conversation is not open"))})
		}
		input.assistant, input.variables = true, owner.Variables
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
		return a.startJob(state)
	}
	if query.Kind == "jobs.forget" {
		err := a.forgetJob(plugin.PackageOf(query.Owner), query.Options.ID)
		cancel()
		return a.deliverWorkspaceQuery(workspaceQueryMsg{state: state, data: workspaceQueryResult(query, map[string]any{"id": query.Options.ID}, err)})
	}
	if query.Kind == "jobs.share" {
		status, share, err := a.shareForPackage(query)
		cancel()
		return tea.Batch(share, a.deliverWorkspaceQuery(workspaceQueryMsg{state: state, data: workspaceQueryResult(query, map[string]any{"id": query.Options.ID, "status": status}, err)}))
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
		input.data = map[string]any{"items": a.fences()}
	}
	if query.Kind == "blocks.get" {
		block, found := a.fence(query.Options.ID)
		cancel()
		var err error
		if !found {
			err = missing("that code block is no longer in the conversation")
		}
		return a.deliverWorkspaceQuery(workspaceQueryMsg{state: state, data: workspaceQueryResult(query, map[string]any{"id": query.Options.ID, "language": block.Language, "text": block.Text}, err)})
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
		if query.Options.Shared {
			text, cut, err := a.sharedShell(shell)
			cancel()
			return a.deliverWorkspaceQuery(workspaceQueryMsg{state: state, data: workspaceQueryResult(query, map[string]any{"buffer": query.Options.Buffer, "text": text, "truncated": cut, "generation": shell.Restarts}, err)})
		}
		lines, truncated := newestLines(clean(terminalText(shell.Screen)), terminalTextLimit)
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

// workspaceQueryResult limits detached callback payloads independently of source read budgets.
func workspaceQueryResult(query plugin.WorkspaceQuery, result any, err error) map[string]any {
	data := map[string]any{"id": query.ID, "kind": query.Kind, "ok": err == nil}
	if err == nil {
		var written bytes.Buffer
		encoder := json.NewEncoder(&written)
		encoder.SetEscapeHTML(false)
		encodeErr := encoder.Encode(result)
		encoded := written.Bytes()
		if encodeErr != nil {
			err = encodeErr
		} else if len(encoded) > 256<<10 && query.Kind != editKind {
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
		var failed queryFailure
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
	if message.file != nil && (state.delivered || state.cancelled) {
		a.keepEdit(message.file, "the extension no longer waits for the edit")
		message.file = nil
	}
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
		if message.file != nil {
			a.keepEdit(message.file, "the extension no longer waits for the edit")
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
		if message.file != nil {
			a.keepEdit(message.file, a.notice)
		}
		return nil
	}
	pending := pluginResultMsg{Edit: message.file, Runtime: state.runtime, Owner: a.keyOwner(), Draft: a.Prompt.String(), Digest: configDigest(a.Config), Target: a.pluginTarget(), Keys: keymapDigest(a.Config), LeaseOwner: state.query.Owner, Lease: state.query.Lease}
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
		if state.query.Kind == pasteKind {
			a.withdrawPaste(state)
			return
		}
		state.cancelled = true
		state.cancel()
	}
}

// reconcileWorkspaceQueries discards dead owners without invoking Lua cleanup from workers.
func (a *App) reconcileWorkspaceQueries(closeAll bool) {
	for id, state := range a.pluginQueries {
		if closeAll || state.runtime != a.plugins || !workspaceQueryLive(state.runtime, state.query) {
			state.cancel()
			a.withdrawPaste(state)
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
