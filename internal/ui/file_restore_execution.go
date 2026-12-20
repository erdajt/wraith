package ui

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/store"
)

type restoreProgress struct {
	root, action  string
	sequence      uint64
	prior, status string
	after         *session.FileState
}

// applyRestore executes one authorized step from exclusively owned, durably reserved history.
// a returned receipt requires fresh history and successful metadata reconciliation before more work.
func applyRestore(ctx context.Context, storage store.Store, history *session.FileHistory) (*restoreProgress, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	intent := history.Restore
	if intent == nil || intent.Applying != 0 {
		return nil, errors.New("file restoration has no unambiguous authorization")
	}
	var record *session.FileCapture
	for i := int(intent.First - history.Low); i < len(history.Records); i++ {
		candidate := &history.Records[i]
		if candidate.Status == "uncertain" {
			return nil, errors.New("file restoration needs explicit recovery")
		}
		if candidate.Status == "pending" {
			record = candidate
			break
		}
	}
	if record == nil {
		return nil, nil
	}

	directory, err := fileDirectory(filepath.Dir(record.Path), false)
	if err != nil {
		return nil, err
	}
	target := fileTarget{path: record.Path, directory: directory}
	before, err := target.image()
	if err == nil && before.State != record.Before.State {
		err = errors.New("file changed before restoration")
	}
	if err = errors.Join(err, ctx.Err()); err != nil {
		return nil, errors.Join(err, directory.Close())
	}

	progress := restoreProgress{root: history.Root, action: intent.Action, sequence: record.Sequence, prior: "pending", status: "pending"}
	intent.Applying = record.Sequence
	if err := storage.SaveFileHistory(*history); err != nil {
		return &progress, errors.Join(err, directory.Close())
	}
	mutation := fileMutation{err: ctx.Err()}
	if mutation.err == nil {
		current := before.State
		current.Device, current.Inode, current.Modified, current.Changed = 0, 0, 0, 0
		switch {
		case current == *record.Intended:
			after, err := target.image()
			if err == nil && after.State != before.State {
				err = errors.New("file changed before restoration")
			}
			mutation.after, mutation.err = after.State, err
		case record.Intended.Exists:
			source := history.Records[record.RestoreFrom-history.Low]
			mutation = target.replace(before, source.Before.Data, os.FileMode(record.Intended.Mode))
		default:
			mutation = target.remove(before)
		}
	}
	mutation.err = errors.Join(mutation.err, directory.Close())
	if mutation.err == nil {
		progress.status, progress.after = "settled", &mutation.after
	} else if mutation.written {
		progress.status = "uncertain"
	}

	if err := saveRestoreProgress(storage, history, progress); err != nil {
		return &progress, errors.Join(mutation.err, err)
	}
	return nil, mutation.err
}

// saveRestoreProgress persists an exact live outcome without repeating the project effect.
// on save failure, discard the owned history and retain the receipt for explicit reconciliation.
func saveRestoreProgress(storage store.Store, history *session.FileHistory, progress restoreProgress) error {
	intent := history.Restore
	if history.Root != progress.root || intent == nil || intent.Action != progress.action || progress.sequence < intent.First || progress.sequence >= history.Next || intent.Applying != 0 && intent.Applying != progress.sequence {
		return errors.New("file restoration progress belongs to another operation")
	}
	if progress.prior != "pending" && progress.prior != "uncertain" || progress.prior == "uncertain" && progress.status != "pending" && progress.status != "invalidated" {
		return errors.New("invalid file restoration progress origin")
	}
	if progress.status != "pending" && progress.status != "settled" && progress.status != "uncertain" && progress.status != "invalidated" || (progress.status == "settled" || progress.status == "invalidated") != (progress.after != nil) {
		return errors.New("invalid file restoration progress")
	}
	record := &history.Records[progress.sequence-history.Low]
	matched := record.Status == progress.status && (record.After == nil && progress.after == nil || record.After != nil && progress.after != nil && *record.After == *progress.after)
	if !matched && record.Status != progress.prior {
		return errors.New("file restoration progress conflicts with its saved outcome")
	}
	if record.Status == "pending" || record.Status == "uncertain" {
		for sequence := intent.First; sequence < record.Sequence; sequence++ {
			status := history.Records[sequence-history.Low].Status
			if status == "pending" || status == "uncertain" {
				return errors.New("file restoration progress skips an unresolved effect")
			}
		}
	}

	record.Status, record.After = progress.status, progress.after
	intent.Applying = 0
	return storage.SaveFileHistory(*history)
}
