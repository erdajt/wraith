package ui

import (
	"errors"
	"math"

	"github.com/erdajt/wraith/internal/session"
)

// appendCaptures reserves a complete batch without splitting retained groups or pruning its sources.
// image bytes and state pointers remain immutable; the candidate owns its record slice.
func appendCaptures(history session.FileHistory, captures []session.FileCapture, maxBytes, maxRecords int) (session.FileHistory, error) {
	if history.Restore != nil {
		return history, errors.New("file restoration must finish before reserving another capture")
	}
	if maxBytes <= 0 || maxBytes > session.MaxHistoryBytes || maxRecords <= 0 || maxRecords > session.MaxHistoryRecords {
		return history, errors.New("invalid file history limits")
	}
	if len(captures) == 0 || len(captures) > maxRecords {
		return history, errors.New("file capture batch exceeds record capacity")
	}
	if history.Next >= math.MaxUint64-uint64(len(captures)) {
		return history, errors.New("file history sequence exhausted")
	}

	total, pin := 0, history.Next
	groups := make(map[uint64]bool)
	identities := make(map[[2]string]bool)
	for _, capture := range captures {
		if len(capture.Before.Data) > maxBytes-total {
			return history, errors.New("file before images exceed history capacity")
		}
		total += len(capture.Before.Data)
		if capture.Group == 0 || capture.Group > history.Next {
			return history, errors.New("invalid file capture group")
		}
		groups[capture.Group] = true
		if capture.Kind == "restore" {
			if capture.RestoreFrom < history.Low || capture.RestoreFrom > capture.RestoreThrough || capture.RestoreThrough >= history.Next {
				return history, errors.New("file restore source is outside retained history")
			}
			pin = min(pin, capture.RestoreFrom)
		}
		identity := [2]string{capture.Action, capture.Path}
		if identities[identity] {
			return history, errors.New("file capture is duplicated in the batch")
		}
		identities[identity] = true
	}

	last := make(map[uint64]int, len(history.Records))
	for i, record := range history.Records {
		if identities[[2]string{record.Action, record.Path}] {
			return history, errors.New("file capture already exists; recover its original record")
		}
		total += len(record.Before.Data)
		last[record.Group] = i
	}

	cut := 0
	for total > maxBytes || len(history.Records)-cut+len(captures) > maxRecords {
		end := cut + 1
		for i := cut; i < end; i++ {
			record := history.Records[i]
			if groups[record.Group] || record.Sequence >= pin {
				return history, errors.New("file history capacity is held by the current capture group or restore source")
			}
			switch record.Status {
			case "settled", "cancelled", "invalidated":
			default:
				return history, errors.New("file history capacity is held by unresolved changes")
			}
			end = max(end, last[record.Group]+1)
			total -= len(record.Before.Data)
		}
		cut = end
	}

	candidate := history
	candidate.Low += uint64(cut)
	candidate.Next += uint64(len(captures))
	candidate.Records = make([]session.FileCapture, len(history.Records)-cut, len(history.Records)-cut+len(captures))
	copy(candidate.Records, history.Records[cut:])
	for i, capture := range captures {
		capture.Sequence, capture.Status, capture.After = history.Next+uint64(i), "pending", nil
		candidate.Records = append(candidate.Records, capture)
	}
	return candidate, nil
}
