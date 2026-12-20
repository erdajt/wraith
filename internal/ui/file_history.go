package ui

import (
	"errors"
	"math"

	"github.com/erdajt/wraith/internal/session"
)

// appendCapture reserves bounded space in validated history without splitting retained groups.
// image bytes and state pointers remain immutable; the candidate owns its record slice.
func appendCapture(history session.FileHistory, capture session.FileCapture, maxBytes, maxRecords int) (session.FileHistory, error) {
	if history.Restore != nil {
		return history, errors.New("file restoration must finish before reserving another capture")
	}
	if maxBytes <= 0 || maxBytes > session.MaxHistoryBytes || maxRecords <= 0 || maxRecords > session.MaxHistoryRecords {
		return history, errors.New("invalid file history limits")
	}
	if len(capture.Before.Data) > maxBytes {
		return history, errors.New("file before image exceeds history capacity")
	}
	if history.Next >= math.MaxUint64-1 {
		return history, errors.New("file history sequence exhausted")
	}
	if capture.Group == 0 || capture.Group > history.Next {
		return history, errors.New("invalid file capture group")
	}

	total := len(capture.Before.Data)
	last := make(map[uint64]int, len(history.Records))
	for i, record := range history.Records {
		if record.Action == capture.Action && record.Path == capture.Path {
			return history, errors.New("file capture already exists; recover its original record")
		}
		total += len(record.Before.Data)
		last[record.Group] = i
	}

	cut := 0
	for total > maxBytes || len(history.Records)-cut+1 > maxRecords {
		end := cut + 1
		for i := cut; i < end; i++ {
			record := history.Records[i]
			if record.Group == capture.Group {
				return history, errors.New("file history capacity is held by the current capture group")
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

	capture.Sequence, capture.Status, capture.After = history.Next, "pending", nil
	candidate := history
	candidate.Low += uint64(cut)
	candidate.Next++
	candidate.Records = make([]session.FileCapture, len(history.Records)-cut+1)
	copy(candidate.Records, history.Records[cut:])
	candidate.Records[len(candidate.Records)-1] = capture
	return candidate, nil
}
