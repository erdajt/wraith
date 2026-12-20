package ui

import (
	"context"
	"errors"
	"slices"

	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/store"
)

type captureAdoption struct {
	identity captureIdentity
	before   []captureOutcome
	after    []captureOutcome
}

// observeCaptureAdoption retains states only; it never infers whether interrupted work succeeded.
func observeCaptureAdoption(ctx context.Context, history session.FileHistory, identity captureIdentity) (*captureAdoption, error) {
	records, err := captureRecords(history, identity)
	if err != nil {
		return nil, err
	}
	adoption := &captureAdoption{identity: identity}
	for _, record := range records {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		before := captureOutcome{status: record.Status}
		if record.After != nil {
			state := *record.After
			before.after = &state
		}
		after := before
		if record.Status == "pending" || record.Status == "uncertain" {
			after.status = "uncertain"
			image, err := pinnedFileImage(record.Path)
			if err == nil {
				state := image.State
				after = captureOutcome{status: "invalidated", after: &state}
			}
		}
		adoption.before = append(adoption.before, before)
		adoption.after = append(adoption.after, after)
	}
	return adoption, nil
}

// saveCaptureAdoption resaves exact observations without changing terminal peers or rereading files.
func saveCaptureAdoption(storage store.Store, history *session.FileHistory, adoption captureAdoption) error {
	records, err := captureRecords(*history, adoption.identity)
	if err != nil {
		return err
	}
	if len(adoption.before) != len(records) || len(adoption.after) != len(records) {
		return errors.New("file adoption has an incomplete action range")
	}
	for i, record := range records {
		before, after := adoption.before[i], adoption.after[i]
		if before.status == "pending" || before.status == "uncertain" {
			if after.status != "invalidated" && after.status != "uncertain" || after.status == "invalidated" && after.after == nil || after.status == "uncertain" && !sameCaptureOutcome(captureOutcome{status: before.status, after: after.after}, before) {
				return errors.New("invalid observed file adoption")
			}
		} else if !sameCaptureOutcome(before, after) {
			return errors.New("file adoption changed an already resolved peer")
		}
		current := captureOutcome{status: record.Status, after: record.After}
		if !sameCaptureOutcome(current, before) && !sameCaptureOutcome(current, after) {
			return errors.New("file adoption conflicts with the saved action")
		}
	}

	candidate := *history
	candidate.Records = slices.Clone(history.Records)
	for i, after := range adoption.after {
		record := &candidate.Records[adoption.identity.first-history.Low+uint64(i)]
		record.Status, record.After = after.status, after.after
	}
	if err := storage.SaveFileHistory(candidate); err != nil {
		return err
	}
	*history = candidate
	return nil
}

func sameCaptureOutcome(left, right captureOutcome) bool {
	return left.status == right.status && (left.after == nil && right.after == nil || left.after != nil && right.after != nil && *left.after == *right.after)
}
