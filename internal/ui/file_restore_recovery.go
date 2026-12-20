package ui

import (
	"context"
	"errors"

	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/store"
)

type restoreResolution struct {
	root, action string
	sequence     uint64
	adopt        bool
}

type restoreFinish struct {
	root, action string
	first        uint64
	count        int
	abandon      bool
}

// resolveRestore records an explicit recovery decision without performing another project effect.
func resolveRestore(ctx context.Context, storage store.Store, history *session.FileHistory, decision restoreResolution) (*restoreProgress, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	intent := history.Restore
	if history.Root != decision.root || intent == nil || intent.Action != decision.action || decision.sequence < intent.First || decision.sequence >= history.Next {
		return nil, errors.New("file restoration decision belongs to another operation")
	}
	for sequence := intent.First; sequence < decision.sequence; sequence++ {
		status := history.Records[sequence-history.Low].Status
		if status == "pending" || status == "uncertain" {
			return nil, errors.New("file restoration decision skips an unresolved effect")
		}
	}
	record := &history.Records[decision.sequence-history.Low]
	if record.Status != "pending" && record.Status != "uncertain" {
		return nil, errors.New("file restoration decision is already resolved")
	}

	current, err := pinnedFileImage(record.Path)
	if err = errors.Join(err, ctx.Err()); err != nil {
		return nil, err
	}
	progress := restoreProgress{root: history.Root, action: intent.Action, sequence: record.Sequence, prior: record.Status, status: "pending"}
	if decision.adopt {
		state := current.State
		progress.status, progress.after = "invalidated", &state
	} else if current.State != record.Before.State {
		return nil, errors.New("file restoration outcome is ambiguous; inspect it before adoption")
	}
	if err := saveRestoreProgress(storage, history, progress); err != nil {
		return &progress, err
	}
	return nil, nil
}

// finishRestore clears only the fixed operation after verification or explicit abandonment.
// retain finish and reload history after a failed save, including when the clear became visible.
func finishRestore(ctx context.Context, storage store.Store, history *session.FileHistory, finish restoreFinish) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if history.Root != finish.root || finish.count <= 0 || finish.count > session.MaxHistoryRecords || finish.first < history.Low || finish.first >= history.Next || uint64(finish.count) != history.Next-finish.first {
		return errors.New("file restoration completion belongs to another history")
	}
	intent := history.Restore
	if intent != nil && (intent.Action != finish.action || intent.First != finish.first || intent.Count != finish.count || intent.Applying != 0) {
		return errors.New("file restoration completion differs from its active intent")
	}
	first := history.Records[finish.first-history.Low]
	for sequence := finish.first; sequence < history.Next; sequence++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		record := history.Records[sequence-history.Low]
		if record.Kind != "restore" || record.Action != finish.action || record.Group != finish.first || record.Writer != first.Writer || record.Generation != first.Generation {
			return errors.New("file restoration completion differs from its reserved effects")
		}
		if record.Status == "uncertain" || record.Status == "pending" && (intent == nil || !finish.abandon) || record.Status != "settled" && !finish.abandon {
			return errors.New("file restoration still has unresolved or abandoned effects")
		}
		if !finish.abandon {
			current, err := pinnedFileImage(record.Path)
			if err != nil {
				return err
			}
			if current.State != *record.After {
				return errors.New("restored file changed before completion")
			}
		}
	}

	if err := ctx.Err(); err != nil {
		return err
	}
	if finish.abandon {
		for i := int(finish.first - history.Low); i < len(history.Records); i++ {
			if history.Records[i].Status == "pending" {
				history.Records[i].Status = "cancelled"
			}
		}
	}
	history.Restore = nil
	return storage.SaveFileHistory(*history)
}
