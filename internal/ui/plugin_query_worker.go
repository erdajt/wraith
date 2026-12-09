package ui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/runner"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/store"
	"github.com/erdajt/wraith/internal/variables"
)

type workspaceQueryInput struct {
	query   plugin.WorkspaceQuery
	runtime *plugin.Runtime
	scans   *workspaceScanStore
	store   store.Store
	history runner.History
	session session.Session
	jobs    []runner.Job
	// waiting holds the jobs a turn is waiting on: they run in the foreground of their conversation.
	waiting   map[string]bool
	directory string
	data      any
	// manager and stopped belong to jobs.stop: where the job is watched until it ends, and whether it was asked to.
	manager *runner.Manager
	stopped bool
	// assistant marks a query a tool answered in place makes: what it returns is read by the model, so it is
	// held to what the model may read, with private values of this snapshot as references.
	assistant bool
	variables variables.Snapshot
}

// metadata describes a job to the query's reader.
func (input workspaceQueryInput) metadata(record runner.Record) map[string]any {
	if input.assistant {
		redact := input.variables.Redact
		record.Command, record.Title, record.Error, record.Directory = redact(record.Command), redact(record.Title), redact(record.Error), redact(record.Directory)
	}
	return workspaceJobMetadata(record)
}

// run retains a source slot through decoding, matching and bounded projection.
func (input workspaceQueryInput) run(ctx context.Context) (any, error) {
	if input.data != nil || input.query.Kind == "jobs.stop" {
		// a stop waits for the job to end, which must not hold one of the slots that bound disk reads.
		return input.read(ctx)
	}
	var result any
	err := input.scans.readSource(ctx, func() error {
		var err error
		result, err = input.read(ctx)
		if err != nil {
			return err
		}
		encoded, err := json.Marshal(result)
		if err == nil && len(encoded) > 256<<10 {
			err = errors.New("workspace query result exceeds 256 kib; request a smaller page")
		}
		if err != nil {
			result = nil
		}
		return err
	})
	return result, err
}

// read reads detached state and bounded disk records without retaining the application or Lua VM.
func (input workspaceQueryInput) read(ctx context.Context) (any, error) {
	query, options := input.query, input.query.Options
	if err := query.Validate(); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if input.data != nil {
		return input.data, nil
	}
	directory := input.directory
	if options.Directory != "" {
		var err error
		directory, err = filepath.Abs(options.Directory)
		if err == nil {
			directory, err = filepath.EvalSymlinks(directory)
		}
		if err != nil {
			return nil, err
		}
	}
	if strings.HasSuffix(query.Kind, ".list") {
		return input.list(ctx, directory)
	}
	if strings.HasPrefix(query.Kind, "jobs.") {
		return input.job(ctx, directory)
	}

	value := input.session
	if options.ID != "" && options.ID != value.ID {
		var err error
		value, err = input.store.LoadContext(ctx, options.ID)
		if err != nil {
			return nil, err
		}
	}
	if !store.SameDirectory(value.Directory, directory) {
		return nil, fmt.Errorf("wrong_directory: original conversation occurred at %s", value.Directory)
	}
	revision := workspaceSessionRevision(value)
	if options.Revision != "" && options.Revision != revision {
		return nil, errors.New("stale_revision: conversation changed")
	}
	if query.Kind == "sessions.get" {
		return workspaceSessionMetadata(value), nil
	}
	if query.Kind == "sessions.message" {
		if options.Index >= len(value.Messages) {
			return nil, errors.New("message index is outside conversation")
		}
		text := value.Messages[options.Index].Content
		if options.Field == "thinking" {
			text = value.Messages[options.Index].Thinking
		}
		if !utf8.ValidString(text) {
			return nil, errors.New("message source contains invalid utf-8")
		}
		if options.From > int64(len(text)) || options.From < int64(len(text)) && !utf8.RuneStart(text[options.From]) {
			return nil, errors.New("message offset is not a valid utf-8 boundary")
		}
		limit := options.Limit
		if limit == 0 {
			limit = 16 << 10
		}
		chunk := workspacePreview(text[options.From:], limit)
		if chunk == "" && options.From < int64(len(text)) {
			return nil, errors.New("message limit is too small for the next rune")
		}
		next := options.From + int64(len(chunk))
		return map[string]any{"revision": revision, "text": chunk, "next": next, "complete": next == int64(len(text))}, nil
	}
	if options.From > int64(len(value.Messages)) {
		return nil, errors.New("message offset is outside conversation")
	}
	limit := options.Limit
	if limit == 0 {
		limit = 40
	}
	end := min(len(value.Messages), int(options.From)+limit)
	items := make([]any, 0, end-int(options.From))
	for index := int(options.From); index < end; index++ {
		message := value.Messages[index]
		identity := workspaceSessionRevision(session.Session{Messages: []session.Message{message}})
		items = append(items, map[string]any{
			"index": index, "id": fmt.Sprintf("%s:%d:%s", value.ID, index, identity), "role": message.Role,
			"preview": workspacePreview(message.Content, 1024), "content_bytes": len(message.Content),
			"thinking_bytes": len(message.Thinking), "edited": message.Edited, "interrupted": message.Interrupted,
		})
	}
	return map[string]any{"items": items, "revision": revision, "next": end, "complete": end == len(value.Messages)}, nil
}

// job resolves live records before disk and keeps local reads separate from model evidence.
func (input workspaceQueryInput) job(ctx context.Context, directory string) (any, error) {
	options := input.query.Options
	var record runner.Record
	for _, job := range input.jobs {
		if job.Record.ID == options.ID {
			record = job.Record
			break
		}
	}
	// a live job carries what it has captured; a saved one is loaded whole only once it may be read.
	loaded := record.ID != ""
	if !loaded {
		// the small record decides who may read before any output is loaded.
		saved, err := input.history.Metadata(ctx, options.ID)
		if errors.Is(err, os.ErrNotExist) {
			if options.Session != "" {
				return nil, missing("no job of this conversation has this id")
			}
			return nil, missing("no job has this id")
		}
		if err != nil {
			return nil, err
		}
		record = saved
	}
	if options.Session != "" && record.Session != options.Session {
		return nil, missing("no job of this conversation has this id")
	}
	if options.Session == "" && record.Session != input.session.ID && !store.SameDirectory(record.Directory, directory) {
		return nil, fmt.Errorf("wrong_directory: command ran at %s", record.Directory)
	}
	if input.query.Kind == "jobs.stop" {
		return input.ended(ctx, record)
	}
	metadata := input.metadata(record)
	if input.query.Kind == "jobs.get" {
		return metadata, nil
	}
	if input.assistant && (!record.ShareOutput || record.OutputHidden) {
		return nil, errWithheld
	}
	if options.Revision != "" && options.Revision != metadata["revision"] {
		return nil, errors.New("stale_revision: command output changed")
	}
	if !loaded {
		var err error
		if record, err = input.history.LoadBounded(ctx, options.ID, 64<<20); err != nil {
			return nil, err
		}
	}
	query := runner.Query{
		From: options.From, Pattern: options.Pattern, Regex: options.Regex, IgnoreCase: options.IgnoreCase,
		Before: options.Before, After: options.After, Limit: options.Limit,
	}
	var page runner.Page
	var err error
	if input.assistant {
		// the assistant searches what it is shown: lines are matched after private values became references,
		// so a pattern cannot test a guess at a value, and a reference in a pattern finds its lines.
		query.Pattern = input.variables.Redact(query.Pattern)
		page, err = runner.ReadOutputContext(ctx, record, query, input.variables)
	} else {
		page, err = runner.ReadLocalOutputContext(ctx, record, query)
	}
	if err != nil {
		return nil, err
	}
	return map[string]any{"revision": metadata["revision"], "page": page, "record": metadata}, ctx.Err()
}

// ended waits for a job that was asked to stop to end, for at most eight seconds, and reports the record it has then.
func (input workspaceQueryInput) ended(ctx context.Context, record runner.Record) (any, error) {
	limit := time.After(8 * time.Second)
	for input.stopped && record.Finished.IsZero() {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-limit:
			return map[string]any{"stopped": true, "record": input.metadata(record)}, nil
		case <-time.After(40 * time.Millisecond):
		}
		live := false
		for _, job := range input.manager.Snapshot() {
			if job.Record.ID == record.ID {
				record, live = job.Record, true
			}
		}
		if !live {
			// the workspace took the finished job over; its saved record says how it ended.
			saved, err := input.history.Metadata(ctx, record.ID)
			if err != nil {
				return nil, err
			}
			record = saved
		}
	}
	return map[string]any{"stopped": input.stopped, "record": input.metadata(record)}, nil
}

// list scans bounded source pages and keeps active state separate from persisted ordering.
func (input workspaceQueryInput) list(ctx context.Context, directory string) (any, error) {
	query := input.query
	root, budget := filepath.Join(input.store.Root, "sessions"), 4
	sessionID := query.Options.Session
	if sessionID == "" && query.Options.Directory == "" {
		sessionID = input.session.ID
	}
	if query.Kind == "jobs.list" {
		root, budget = input.history.Root, 4
	}
	filter := query.Kind + "\x00" + root + "\x00" + directory + "\x00" + sessionID
	page, err := input.scans.page(ctx, input.runtime, query, root, filter, budget, func(id string) (any, error) {
		if query.Kind == "sessions.list" {
			value, err := input.store.LoadBounded(ctx, id, 16<<20)
			if err != nil || value.Parent != query.Options.Session || !store.SameDirectory(value.Directory, directory) {
				return nil, err
			}
			return workspaceSessionMetadata(value), nil
		}
		value, err := input.history.Metadata(ctx, id)
		if err != nil || sessionID != "" && value.Session != sessionID || sessionID == "" && !store.SameDirectory(value.Directory, directory) {
			return nil, err
		}
		return input.metadata(value), nil
	})
	if err != nil {
		return nil, err
	}
	key := "updated"
	if query.Kind == "jobs.list" {
		key = "started"
	}
	sort.SliceStable(page.Items, func(i, j int) bool {
		return fmt.Sprint(page.Items[i].(map[string]any)[key]) > fmt.Sprint(page.Items[j].(map[string]any)[key])
	})
	active := []any{}
	if query.Options.Cursor == "" {
		if query.Kind == "sessions.list" && query.Options.Session == "" && store.SameDirectory(input.session.Directory, directory) {
			active = append(active, workspaceSessionMetadata(input.session))
		}
		if query.Kind == "jobs.list" {
			for _, job := range input.jobs {
				if sessionID != "" && job.Record.Session == sessionID || sessionID == "" && store.SameDirectory(job.Record.Directory, directory) {
					metadata := input.metadata(job.Record)
					metadata["waiting"] = input.waiting[job.Record.ID]
					active = append(active, metadata)
				}
			}
		}
	}
	return map[string]any{"page": page, "active": active}, nil
}
