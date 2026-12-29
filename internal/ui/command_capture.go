package ui

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/erdajt/wraith/internal/diff"
	"github.com/erdajt/wraith/internal/judge"
	"github.com/erdajt/wraith/internal/runner"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/variables"
)

type commandObservation struct {
	progress captureProgress
	writes   []fileWrite
	err      error
}

// capturedCommandPaths names only outputs bound to the runner's frozen directory and environment: what a package says its
// job writes, or what a command names itself.
func capturedCommandPaths(record runner.Record) ([]string, error) {
	named := record.Writes
	if record.Owner == "" {
		named = judge.Writes(record.Command)
	}
	if len(named) == 0 {
		return nil, nil
	}
	if record.Environment == nil {
		return nil, errors.New("file capture requires a frozen command environment")
	}
	directory, err := fileDirectory(record.Directory, false)
	if err != nil {
		return nil, fmt.Errorf("capture command directory: %w", err)
	}
	if err := directory.Close(); err != nil {
		return nil, err
	}

	var paths []string
	for _, path := range named {
		if slices.Contains(strings.Split(path, "/"), "..") {
			return nil, errors.New("file capture cannot resolve parent traversal in a command output")
		}
		if record.Owner == "" && (path == "~" || strings.HasPrefix(path, "~/")) {
			home := ""
			for _, entry := range record.Environment {
				if value, ok := strings.CutPrefix(entry, "HOME="); ok {
					home = value
				}
			}
			directory, err := fileDirectory(home, false)
			if err != nil {
				return nil, fmt.Errorf("capture command home: %w", err)
			}
			if err := directory.Close(); err != nil {
				return nil, err
			}
			path = filepath.Join(home, strings.TrimPrefix(path[1:], "/"))
		}
		if !filepath.IsAbs(path) {
			path = filepath.Join(record.Directory, path)
		}
		path = filepath.Clean(path)
		if len(path) > session.MaxHistoryPathBytes || !utf8.ValidString(path) || strings.ContainsRune(path, 0) {
			return nil, errors.New("invalid command output path")
		}
		if !slices.Contains(paths, path) {
			paths = append(paths, path)
			if len(paths) > watchedMost {
				return nil, errors.New("command names too many file outputs to capture")
			}
		}
	}
	return paths, nil
}

// prepareCapturedCommand reserves every named output together before the command may start.
func prepareCapturedCommand(ctx context.Context, history session.FileHistory, record runner.Record, group uint64, maxBytes, maxRecords int) (session.FileHistory, captureIdentity, error) {
	paths, err := capturedCommandPaths(record)
	if err != nil || len(paths) == 0 {
		return history, captureIdentity{}, err
	}
	var captures []session.FileCapture
	total := 0
	for _, path := range paths {
		if err := ctx.Err(); err != nil {
			return history, captureIdentity{}, err
		}
		before, err := pinnedFileImage(path)
		if err != nil {
			return history, captureIdentity{}, fmt.Errorf("capture command output %s: %w", path, err)
		}
		if !utf8.Valid(before.Data) || len(before.Data) > maxBytes-total {
			return history, captureIdentity{}, errors.New("command outputs exceed the text capture budget")
		}
		total += len(before.Data)
		captures = append(captures, session.FileCapture{Path: path, Before: before})
	}
	if err := ctx.Err(); err != nil {
		return history, captureIdentity{}, err
	}
	request := captureRequest{writer: record.Session, generation: record.Generation, action: record.ID, kind: "command", group: group}
	return reserveCaptures(history, captures, request, maxBytes, maxRecords)
}

// guardCapturedCommand rechecks the approved target mapping and baselines immediately before launch.
func guardCapturedCommand(history session.FileHistory, identity captureIdentity, command runner.Record) error {
	records, err := capturedCommandRecords(history, identity, command)
	if err != nil {
		return err
	}
	for _, record := range records {
		current, err := pinnedFileImage(record.Path)
		if err != nil || current.State != record.Before.State {
			return errors.New("command output changed before launch")
		}
	}
	return nil
}

func capturedCommandRecords(history session.FileHistory, identity captureIdentity, command runner.Record) ([]session.FileCapture, error) {
	records, err := captureRecords(history, identity)
	if err != nil {
		return nil, err
	}
	paths, err := capturedCommandPaths(command)
	if err != nil {
		return nil, err
	}
	if command.ID != identity.action || command.Session != identity.writer || command.Generation != identity.generation || len(paths) != len(records) {
		return nil, errors.New("command no longer matches its captured outputs")
	}
	for i, record := range records {
		if record.Kind != "command" || record.Status != "pending" || record.Path != paths[i] {
			return nil, errors.New("command capture no longer awaits this launch")
		}
	}
	return records, nil
}

// observeCapturedCommand records finished effects; only a live no-start proof permits cancellation.
func observeCapturedCommand(history session.FileHistory, identity captureIdentity, started bool, values variables.Snapshot) (commandObservation, error) {
	records, err := captureRecords(history, identity)
	if err != nil {
		return commandObservation{}, err
	}
	if len(records) > watchedMost {
		return commandObservation{}, errors.New("command capture exceeds its output limit")
	}
	for _, record := range records {
		if record.Kind != "command" || record.Status != "pending" {
			return commandObservation{}, errors.New("command capture no longer awaits observation")
		}
	}

	result := commandObservation{progress: captureProgress{identity: identity}}
	for _, record := range records {
		if !started {
			result.progress.outcomes = append(result.progress.outcomes, captureOutcome{status: "cancelled"})
			continue
		}
		after, err := pinnedFileImage(record.Path)
		if err == nil && !utf8.Valid(after.Data) {
			err = errors.New("command output is no longer text")
		}
		if err != nil {
			result.progress.outcomes = append(result.progress.outcomes, captureOutcome{status: "uncertain"})
			result.err = errors.Join(result.err, fmt.Errorf("observe command output %s: %w", record.Path, err))
			continue
		}
		state := after.State
		result.progress.outcomes = append(result.progress.outcomes, captureOutcome{status: "settled", after: &state})

		beforeText, afterText := string(record.Before.Data), string(after.Data)
		if beforeText == afterText && record.Before.State.Exists == after.State.Exists {
			continue
		}
		unified, added, removed := diff.Unified(beforeText, afterText, 3)
		privateBefore, privateAfter := values.Redact(beforeText), values.Redact(afterText)
		if privateBefore != beforeText || privateAfter != afterText {
			unified, _, _ = diff.Unified(privateBefore, privateAfter, 3)
		}
		unified = values.Redact(unified)
		if len(unified) > diffKept {
			unified = unified[:strings.LastIndexByte(unified[:diffKept], '\n')+1] + "… the rest of the diff is not kept"
		}
		result.writes = append(result.writes, fileWrite{path: record.Path, existed: record.Before.State.Exists, label: values.Redact(record.Path), unified: unified, added: added, removed: removed})
	}
	return result, nil
}
