package ui

import (
	"errors"
	"slices"

	"github.com/erdajt/wraith/internal/session"
)

type restoreSelection struct {
	boundary           uint64
	writer, generation string
}

type restorePath struct {
	path          string
	from, through uint64
}

// planRestore selects retained transitions; the caller still verifies current files before reservation.
func planRestore(history session.FileHistory, selection restoreSelection) ([]restorePath, []string, error) {
	if history.Restore != nil {
		return nil, nil, errors.New("file restoration must finish before selecting another restore")
	}
	checkpoint := selection.boundary != 0
	if checkpoint {
		if selection.writer != "" || selection.generation != "" || selection.boundary < history.Low || selection.boundary > history.Next {
			return nil, nil, errors.New("file checkpoint is outside retained history")
		}
	} else if selection.writer == "" || selection.generation == "" {
		return nil, nil, errors.New("file undo has no selected turn")
	}

	covered := make(map[uint64]bool)
	cutoffs := make(map[string]uint64)
	for _, record := range history.Records {
		if checkpoint || record.Kind != "restore" || record.Status != "settled" {
			continue
		}
		for sequence := max(history.Low, record.RestoreFrom); sequence <= record.RestoreThrough; sequence++ {
			original := history.Records[sequence-history.Low]
			if original.Kind == "restore" || original.Status != "settled" || original.Path != record.Path {
				continue
			}
			covered[sequence] = true
			if original.Writer == selection.writer && original.Generation == selection.generation {
				cutoffs[original.Path] = max(cutoffs[original.Path], sequence)
			}
		}
	}

	paths := make(map[string]bool)
	for _, record := range history.Records {
		if record.Status == "cancelled" {
			continue
		}
		if checkpoint && record.Sequence >= selection.boundary || !checkpoint && record.Kind != "restore" && record.Writer == selection.writer && record.Generation == selection.generation && record.Sequence > cutoffs[record.Path] {
			paths[record.Path] = true
		}
	}
	ordered := make([]string, 0, len(paths))
	for path := range paths {
		ordered = append(ordered, path)
	}
	slices.Sort(ordered)

	var selected []restorePath
	var conflicts []string
	for _, path := range ordered {
		planned, ok := restoreChain(history.Records, path, selection, covered, cutoffs[path])
		if !ok {
			conflicts = append(conflicts, path)
			continue
		}
		selected = append(selected, planned)
	}
	if checkpoint && len(conflicts) > 0 {
		return nil, conflicts, errors.New("file checkpoint crosses changes that cannot be restored")
	}
	return selected, conflicts, nil
}

// restoreChain collapses one continuous suffix without crossing another writer's unconsumed work.
func restoreChain(records []session.FileCapture, path string, selection restoreSelection, covered map[uint64]bool, cutoff uint64) (restorePath, bool) {
	planned := restorePath{path: path}
	var expected session.FileState
	for i := len(records) - 1; i >= 0; i-- {
		record := records[i]
		if record.Sequence < selection.boundary {
			break
		}
		if record.Path != path || record.Status == "cancelled" {
			continue
		}
		own := record.Kind != "restore" && record.Writer == selection.writer && record.Generation == selection.generation && record.Sequence > cutoff
		blocked := record.Status != "settled" || planned.through != 0 && *record.After != expected
		if selection.boundary == 0 && record.Kind != "restore" && !own && !covered[record.Sequence] {
			blocked = true
		}
		if blocked {
			if selection.boundary != 0 || planned.from == 0 {
				return restorePath{}, false
			}
			break
		}

		if planned.through == 0 {
			planned.through = record.Sequence
		}
		if selection.boundary != 0 || own {
			planned.from = record.Sequence
		}
		expected = record.Before.State
	}
	return planned, planned.from != 0
}
