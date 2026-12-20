package ui

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"path/filepath"
	"slices"

	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/store"
)

type captureRequest struct {
	writer, generation, action, kind string
	group                            uint64
}

type captureIdentity struct {
	root, writer, generation, action string
	first                            uint64
	count                            int
}

type captureOutcome struct {
	status string
	after  *session.FileState
}

type captureProgress struct {
	identity captureIdentity
	outcomes []captureOutcome
}

// prepareCapturedChange reserves one frozen write, sharing its immutable before image.
func prepareCapturedChange(history session.FileHistory, change fileChange, request captureRequest, maxBytes, maxRecords int) (session.FileHistory, captureIdentity, error) {
	identity := captureIdentity{root: history.Root, writer: request.writer, generation: request.generation, action: request.action, first: history.Next, count: 1}
	if request.kind != "host" && request.kind != "editor" || !filepath.IsAbs(change.target) || filepath.Clean(change.target) != change.target || len(change.Content) > changeLimit {
		return history, identity, errors.New("invalid captured file change")
	}
	if change.before.State.Exists && string(change.before.Data) == change.Content {
		return history, identity, errors.New("unchanged text needs no capture")
	}

	intended := changeIntended(change)
	return reserveCaptures(history, []session.FileCapture{{Path: change.target, Before: change.before, Intended: &intended}}, request, maxBytes, maxRecords)
}

// reserveCaptures assigns one original action and preserves its turn's retained group.
func reserveCaptures(history session.FileHistory, captures []session.FileCapture, request captureRequest, maxBytes, maxRecords int) (session.FileHistory, captureIdentity, error) {
	identity := captureIdentity{root: history.Root, writer: request.writer, generation: request.generation, action: request.action, first: history.Next, count: len(captures)}
	group := request.group
	if group == 0 || group > history.Next || request.kind == "editor" {
		group = history.Next
	}
	found := false
	for _, record := range history.Records {
		if record.Action == request.action {
			return history, identity, errors.New("file capture action already exists; recover its original records")
		}
		for _, capture := range captures {
			if record.Path == capture.Path && (record.Status == "pending" || record.Status == "uncertain") {
				return history, identity, errors.New("an unresolved file change already owns this path")
			}
		}
		if !found && request.kind != "editor" && (record.Kind == "host" || record.Kind == "command") && record.Writer == request.writer && record.Generation == request.generation {
			group, found = record.Group, true
		}
	}

	for i := range captures {
		captures[i].Group, captures[i].Writer, captures[i].Generation = group, request.writer, request.generation
		captures[i].Action, captures[i].Kind = request.action, request.kind
	}
	candidate, err := appendCaptures(history, captures, maxBytes, maxRecords)
	return candidate, identity, err
}

// applyCapturedChange runs one authorized write and persists its outcome even after cancellation.
// the caller transfers immutable change data and must have saved the reservation before authorization.
func applyCapturedChange(ctx context.Context, storage store.Store, history *session.FileHistory, identity captureIdentity, change fileChange) (fileMutation, *captureProgress, error) {
	record, err := capturedChangeRecord(*history, identity, change)
	if err != nil {
		return fileMutation{}, nil, err
	}

	mutation := fileMutation{err: ctx.Err()}
	if mutation.err == nil {
		mutation = writeChange(&change)
	}
	outcome := captureOutcome{status: "cancelled"}
	if mutation.err == nil {
		outcome.status, outcome.after = "settled", &mutation.after
		if record.Kind == "editor" {
			outcome.status = "invalidated"
		}
	} else if mutation.written {
		outcome.status = "uncertain"
	}
	progress := captureProgress{identity: identity, outcomes: []captureOutcome{outcome}}
	if err := saveCaptureProgress(storage, history, progress); err != nil {
		return mutation, &progress, err
	}
	return mutation, nil, nil
}

// capturedChangeRecord checks the same reservation before authorization and execution.
func capturedChangeRecord(history session.FileHistory, identity captureIdentity, change fileChange) (session.FileCapture, error) {
	records, err := captureRecords(history, identity)
	if err != nil {
		return session.FileCapture{}, err
	}
	record := records[0]
	if len(records) != 1 || record.Kind == "command" || record.Status != "pending" || record.Path != change.target || record.Before.State != change.before.State || len(change.Content) > changeLimit || record.Intended == nil || *record.Intended != changeIntended(change) {
		return session.FileCapture{}, errors.New("captured file change no longer matches its authorized effect")
	}
	return record, nil
}

// saveCaptureProgress reconciles exact live outcomes without repeating their filesystem effects.
func saveCaptureProgress(storage store.Store, history *session.FileHistory, progress captureProgress) error {
	records, err := captureRecords(*history, progress.identity)
	if err != nil {
		return err
	}
	if len(progress.outcomes) != len(records) {
		return errors.New("file capture progress has an incomplete outcome range")
	}
	for i, record := range records {
		outcome := progress.outcomes[i]
		success := outcome.status == "settled" && record.Kind != "editor" || outcome.status == "invalidated" && record.Kind == "editor"
		if !success && outcome.status != "cancelled" && outcome.status != "uncertain" || success != (outcome.after != nil) {
			return errors.New("invalid live file capture outcome")
		}
		if success && record.Intended != nil {
			intended := *outcome.after
			intended.Device, intended.Inode, intended.Modified, intended.Changed = 0, 0, 0, 0
			if intended != *record.Intended {
				return errors.New("file capture outcome differs from its intended state")
			}
		}
		matched := record.Status == outcome.status && (record.After == nil && outcome.after == nil || record.After != nil && outcome.after != nil && *record.After == *outcome.after)
		if record.Status != "pending" && !matched {
			return errors.New("file capture progress conflicts with its saved outcome")
		}
	}

	candidate := *history
	candidate.Records = slices.Clone(history.Records)
	for i, outcome := range progress.outcomes {
		record := &candidate.Records[progress.identity.first-history.Low+uint64(i)]
		record.Status, record.After = outcome.status, outcome.after
	}
	if err := storage.SaveFileHistory(candidate); err != nil {
		return err
	}
	*history = candidate
	return nil
}

// captureRecords refuses partial or mismatched receipts while permitting later unrelated reservations.
func captureRecords(history session.FileHistory, identity captureIdentity) ([]session.FileCapture, error) {
	if history.Restore != nil {
		return nil, errors.New("file restoration must be resolved before changing original captures")
	}
	return originalCaptureRecords(history, identity)
}

func originalCaptureRecords(history session.FileHistory, identity captureIdentity) ([]session.FileCapture, error) {
	if history.Root != identity.root || identity.count < 1 || identity.count > session.MaxHistoryRecords || identity.first < history.Low || identity.first >= history.Next || uint64(identity.count) > history.Next-identity.first {
		return nil, errors.New("file capture range belongs to another operation")
	}
	records := history.Records[identity.first-history.Low : identity.first-history.Low+uint64(identity.count)]
	first := records[0]
	if first.Kind != "host" && first.Kind != "command" && first.Kind != "editor" || first.Kind != "command" && identity.count != 1 {
		return nil, errors.New("invalid original file capture range")
	}
	paths := make(map[string]bool, len(records))
	for _, record := range history.Records {
		inside := record.Sequence >= identity.first && record.Sequence-identity.first < uint64(identity.count)
		if !inside && record.Action != identity.action {
			continue
		}
		if !inside || record.Action != identity.action || record.Writer != identity.writer || record.Generation != identity.generation || record.Kind != first.Kind || record.Group != first.Group || paths[record.Path] {
			return nil, errors.New("file capture range differs from its complete original action")
		}
		paths[record.Path] = true
	}
	return records, nil
}

func changeIntended(change fileChange) session.FileState {
	mode := uint32(0o644)
	if change.before.State.Exists {
		mode = change.before.State.Mode
	}
	return session.FileState{Exists: true, Mode: mode, Size: int64(len(change.Content)), Hash: fmt.Sprintf("%x", sha256.Sum256([]byte(change.Content)))}
}
