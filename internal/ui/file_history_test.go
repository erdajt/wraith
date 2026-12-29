package ui

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/store"
)

func TestCaptureReservation(t *testing.T) {
	for _, tc := range []struct {
		name           string
		groups         []uint64
		bytes, records int
		low, wantLow   uint64
		change         func(*session.FileHistory, *session.FileCapture)
	}{
		{name: "exact fit", groups: []uint64{1, 2}, bytes: 3, records: 3, wantLow: 1},
		{name: "byte limit", groups: []uint64{1, 2}, bytes: 2, records: 8, wantLow: 2},
		{name: "record limit", groups: []uint64{1, 2}, bytes: 8, records: 2, wantLow: 2},
		{name: "two prefixes", groups: []uint64{1, 2, 3}, bytes: 2, records: 8, wantLow: 3},
		{name: "interleaved", groups: []uint64{1, 6, 1}, low: 6, bytes: 8, records: 3, wantLow: 9},
		{name: "expanded closure", groups: []uint64{1, 2, 1, 2, 5}, bytes: 8, records: 5, wantLow: 5},
		{name: "expired group", groups: []uint64{1, 6}, low: 5, bytes: 2, records: 8, wantLow: 6},
		{name: "empty", bytes: 1, records: 1, low: 7, wantLow: 7},
		{name: "active restoration", groups: []uint64{1, 2}, bytes: 8, records: 8, change: func(h *session.FileHistory, _ *session.FileCapture) {
			record := &h.Records[1]
			record.Kind, record.Path, record.Intended = "restore", h.Records[0].Path, &record.Before.State
			record.RestoreFrom, record.RestoreThrough = 1, 1
			h.Restore = &session.FileRestore{Action: record.Action, First: 2, Count: 1}
		}},
		{name: "all pruned", groups: []uint64{1, 2}, bytes: 1, records: 1, wantLow: 3},
		{name: "pending pin", groups: []uint64{1}, bytes: 1, records: 8, change: func(h *session.FileHistory, _ *session.FileCapture) {
			h.Records[0].Status, h.Records[0].After = "pending", nil
		}},
		{name: "uncertain pin", groups: []uint64{1}, bytes: 8, records: 1, change: func(h *session.FileHistory, _ *session.FileCapture) {
			h.Records[0].Status = "uncertain"
		}},
		{name: "pin in expanded prefix", groups: []uint64{1, 2, 1}, bytes: 3, records: 8, change: func(h *session.FileHistory, _ *session.FileCapture) {
			h.Records[1].Status, h.Records[1].After = "pending", nil
		}},
		{name: "pin after sufficient prefix", groups: []uint64{1, 2}, bytes: 2, records: 8, wantLow: 2, change: func(h *session.FileHistory, _ *session.FileCapture) {
			h.Records[1].Status, h.Records[1].After = "pending", nil
		}},
		{name: "incoming group pin", groups: []uint64{1, 2}, bytes: 2, records: 8, change: func(_ *session.FileHistory, c *session.FileCapture) {
			c.Group = 1
		}},
		{name: "old incoming group", groups: []uint64{5}, low: 5, bytes: 2, records: 2, wantLow: 5, change: func(_ *session.FileHistory, c *session.FileCapture) {
			c.Group = 1
		}},
		{name: "closed failures", groups: []uint64{1, 2}, bytes: 1, records: 1, wantLow: 3, change: func(h *session.FileHistory, _ *session.FileCapture) {
			h.Records[0].Status, h.Records[0].After = "cancelled", nil
			h.Records[1].Status = "invalidated"
		}},
		{name: "duplicate before pruning", groups: []uint64{1}, bytes: 1, records: 1, change: func(h *session.FileHistory, c *session.FileCapture) {
			c.Action, c.Path = h.Records[0].Action, h.Records[0].Path
		}},
		{name: "same action another path", groups: []uint64{1}, bytes: 1, records: 1, wantLow: 2, change: func(h *session.FileHistory, c *session.FileCapture) {
			c.Action = h.Records[0].Action
		}},
		{name: "own image too large", bytes: 1, records: 1, change: func(_ *session.FileHistory, c *session.FileCapture) {
			c.Before.Data = []byte("aa")
			c.Before.State.Size, c.Before.State.Hash = 2, fmt.Sprintf("%x", sha256.Sum256(c.Before.Data))
		}},
		{name: "zero group", bytes: 1, records: 1, change: func(_ *session.FileHistory, c *session.FileCapture) { c.Group = 0 }},
		{name: "future group", bytes: 1, records: 1, change: func(h *session.FileHistory, c *session.FileCapture) { c.Group = h.Next + 1 }},
		{name: "last sequence", bytes: 1, records: 1, low: math.MaxUint64 - 2, wantLow: math.MaxUint64 - 2},
		{name: "exhausted sequence", bytes: 1, records: 1, low: math.MaxUint64 - 1},
		{name: "hard limits", bytes: session.MaxHistoryBytes, records: session.MaxHistoryRecords, wantLow: 1},
		{name: "zero bytes", bytes: 0, records: 1},
		{name: "zero records", bytes: 1, records: 0},
		{name: "excess bytes", bytes: session.MaxHistoryBytes + 1, records: 1},
		{name: "excess records", bytes: 1, records: session.MaxHistoryRecords + 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			history := session.FileHistory{Version: 1, Root: session.ID(), Low: max(1, tc.low)}
			history.Records = make([]session.FileCapture, 0, len(tc.groups)+4)
			image := session.FileImage{Data: []byte("a"), State: session.FileState{Exists: true, Mode: 0o640, Size: 1, Hash: fmt.Sprintf("%x", sha256.Sum256([]byte("a")))}}
			capture := session.FileCapture{Writer: session.ID(), Generation: session.ID(), Kind: "command", Before: image, After: &image.State, Status: "settled"}
			for i, group := range tc.groups {
				capture.Sequence, capture.Group = history.Low+uint64(i), group
				capture.Action, capture.Path = session.ID(), fmt.Sprintf("/project/%d", i)
				history.Records = append(history.Records, capture)
			}
			history.Next = history.Low + uint64(len(history.Records))
			capture.Action, capture.Path, capture.Group = session.ID(), "/project/new", history.Next
			if tc.change != nil {
				tc.change(&history, &capture)
			}
			before, err := json.Marshal(history)
			if err != nil {
				t.Fatal(err)
			}

			candidate, err := appendCaptures(history, []session.FileCapture{capture}, tc.bytes, tc.records)
			if (err != nil) != (tc.wantLow == 0) {
				t.Fatalf("reservation: %v", err)
			}
			if err == nil {
				cut := int(tc.wantLow - history.Low)
				capture.Sequence, capture.Status, capture.After = history.Next, "pending", nil
				last := len(candidate.Records) - 1
				if candidate.Root != history.Root || candidate.Version != history.Version || candidate.Low != tc.wantLow || candidate.Next != history.Next+1 || last != len(history.Records)-cut {
					t.Fatalf("reservation bounds: %+v", candidate)
				}
				if !reflect.DeepEqual(candidate.Records[:last], history.Records[cut:]) || !reflect.DeepEqual(candidate.Records[last], capture) {
					t.Fatal("reservation changed retained evidence or the pending capture")
				}
				if last > 0 {
					candidate.Records[0].Status = "invalidated"
				}
			} else if !reflect.DeepEqual(candidate, history) {
				t.Fatal("refused reservation returned changed authority")
			}

			after, err := json.Marshal(history)
			if err != nil || !bytes.Equal(before, after) {
				t.Fatalf("reservation or candidate mutation changed the input: %v", err)
			}
		})
	}
}

func TestCaptureReservationPersistsObservedImages(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "notes.txt")
	if err := os.WriteFile(path, []byte("original\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	before, err := session.ObserveFile(path)
	if err != nil {
		t.Fatal(err)
	}
	intended := session.FileState{Exists: true, Mode: before.State.Mode, Size: 4, Hash: fmt.Sprintf("%x", sha256.Sum256([]byte("new\n")))}
	capture := session.FileCapture{Writer: session.ID(), Generation: session.ID(), Action: session.ID(), Kind: "host", Path: path, Before: before, Intended: &intended, Group: 9}
	history := session.FileHistory{Version: 1, Root: session.ID(), Low: 6, Next: 9}
	for i, group := range []uint64{1, 6, 1} {
		history.Records = append(history.Records, session.FileCapture{Sequence: 6 + uint64(i), Group: group, Writer: capture.Writer, Generation: session.ID(), Action: session.ID(), Kind: "command", Path: path, Before: before, After: &before.State, Status: "settled"})
	}
	storage := store.Store{Root: filepath.Join(directory, "private")}
	if err := storage.SaveFileHistory(history); err != nil {
		t.Fatal(err)
	}
	loaded, err := storage.FileHistory(history.Root)
	if err != nil {
		t.Fatal(err)
	}

	candidate, err := appendCaptures(loaded, []session.FileCapture{capture}, 64, 3)
	if err != nil {
		t.Fatal(err)
	}
	if err := storage.SaveFileHistory(candidate); err != nil {
		t.Fatal(err)
	}
	loaded, err = storage.FileHistory(history.Root)
	if err != nil {
		t.Fatal(err)
	}
	capture.Sequence, capture.Status = 9, "pending"
	want := session.FileHistory{Version: 1, Root: history.Root, Low: 9, Next: 10, Records: []session.FileCapture{capture}}
	if !reflect.DeepEqual(loaded, want) {
		t.Fatal("persisted reservation lost absolute bounds, ownership or exact before/intended evidence")
	}
	after, err := session.ObserveFile(path)
	if err != nil || !reflect.DeepEqual(after, before) {
		t.Fatalf("reservation changed the project file: %v", err)
	}
}

func TestCaptureBatch(t *testing.T) {
	for _, tc := range []struct {
		name           string
		bytes, records int
		change         func(*session.FileHistory, *[]session.FileCapture)
		low            uint64
	}{
		{name: "exact batch", bytes: 20, records: 5, low: 1},
		{name: "complete prefix", bytes: 19, records: 4, low: 2},
		{name: "combined bytes", bytes: 8, records: 5},
		{name: "combined records", bytes: 20, records: 1},
		{name: "empty batch", bytes: 20, records: 5, change: func(_ *session.FileHistory, c *[]session.FileCapture) { *c = nil }},
		{name: "duplicate within batch", bytes: 9, records: 2, change: func(_ *session.FileHistory, c *[]session.FileCapture) {
			(*c)[1].Path = (*c)[0].Path
		}},
		{name: "later source pin", bytes: 10, records: 4, change: func(h *session.FileHistory, c *[]session.FileCapture) {
			for i := range *c {
				(*c)[i].Kind, (*c)[i].RestoreFrom, (*c)[i].RestoreThrough = "restore", 3-uint64(i), 3-uint64(i)
				source := &h.Records[2-i]
				(*c)[i].Path, (*c)[i].Intended = source.Path, &source.Before.State
				source.After = &(*c)[i].Before.State
			}
		}},
		{name: "group across source pin", bytes: 19, records: 4, change: func(h *session.FileHistory, c *[]session.FileCapture) {
			h.Records[2].Group = 1
			(*c)[1].Kind, (*c)[1].RestoreFrom, (*c)[1].RestoreThrough = "restore", 2, 2
			(*c)[1].Path, (*c)[1].Intended = h.Records[1].Path, &h.Records[1].Before.State
			h.Records[1].After = &(*c)[1].Before.State
		}},
		{name: "exhausted batch sequence", bytes: 20, records: 5, change: func(h *session.FileHistory, c *[]session.FileCapture) {
			h.Low, h.Next = math.MaxUint64-5, math.MaxUint64-2
			for i := range h.Records {
				h.Records[i].Sequence, h.Records[i].Group = h.Low+uint64(i), h.Low+uint64(i)
			}
		}},
		{name: "last batch sequence", bytes: 20, records: 5, low: math.MaxUint64 - 6, change: func(h *session.FileHistory, c *[]session.FileCapture) {
			h.Low, h.Next = math.MaxUint64-6, math.MaxUint64-3
			for i := range h.Records {
				h.Records[i].Sequence, h.Records[i].Group = h.Low+uint64(i), h.Low+uint64(i)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			history := session.FileHistory{Version: 1, Root: session.ID(), Low: 1, Next: 4}
			var captures []session.FileCapture
			action := session.ID()
			for i, data := range []string{"x", "0123456789", "", "new text", "b"} {
				image := session.FileImage{Data: []byte(data), State: session.FileState{Exists: true, Mode: 0o640, Size: int64(len(data)), Hash: fmt.Sprintf("%x", sha256.Sum256([]byte(data)))}}
				record := session.FileCapture{Sequence: uint64(i + 1), Group: uint64(i + 1), Writer: session.ID(), Generation: session.ID(), Action: action, Kind: "command", Path: fmt.Sprintf("/project/%d", i), Before: image, After: &image.State, Status: "settled"}
				if i < 3 {
					record.Action = session.ID()
					history.Records = append(history.Records, record)
				} else {
					record.Group = history.Next
					captures = append(captures, record)
				}
			}
			if tc.change != nil {
				tc.change(&history, &captures)
			}
			before, err := json.Marshal([]any{history, captures})
			if err != nil {
				t.Fatal(err)
			}
			candidate, err := appendCaptures(history, captures, tc.bytes, tc.records)
			if (err != nil) != (tc.low == 0) {
				t.Fatalf("batch reservation: %v", err)
			}
			if err == nil {
				if candidate.Low != tc.low || candidate.Next != history.Next+uint64(len(captures)) {
					t.Fatalf("batch bounds: low=%d, next=%d", candidate.Low, candidate.Next)
				}
				for i, record := range candidate.Records[len(candidate.Records)-len(captures):] {
					wanted := captures[i]
					wanted.Sequence, wanted.Status, wanted.After = history.Next+uint64(i), "pending", nil
					if !reflect.DeepEqual(record, wanted) {
						t.Fatal("batch changed capture authority")
					}
				}
				candidate.Records[0].Status = "invalidated"
			} else if !reflect.DeepEqual(candidate, history) {
				t.Fatal("refused batch changed authority")
			}
			after, err := json.Marshal([]any{history, captures})
			if err != nil || !bytes.Equal(before, after) {
				t.Fatalf("batch changed its inputs: %v", err)
			}
		})
	}
}
