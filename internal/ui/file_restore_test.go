package ui

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/store"
)

func TestRestoreObservedTimeline(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "notes.txt")
	if err := os.WriteFile(path, []byte("A\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	parent, err := fileDirectory(directory, false)
	if err != nil {
		t.Fatal(err)
	}
	defer parent.Close()
	target := fileTarget{path: path, directory: parent}
	storage := store.Store{Root: filepath.Join(directory, "private")}
	history := session.FileHistory{Version: 1, Root: session.ID(), Low: 1, Next: 1}
	writer, first, second, third := session.ID(), session.ID(), session.ID(), session.ID()
	save := func() {
		t.Helper()
		if err := storage.SaveFileHistory(history); err != nil {
			t.Fatal(err)
		}
		loaded, err := storage.FileHistory(history.Root)
		if err != nil || !reflect.DeepEqual(loaded, history) {
			t.Fatalf("timeline persistence: %v", err)
		}
		history = loaded
	}
	apply := func(generation, text string, from, through uint64) {
		t.Helper()
		before, err := session.ObserveFile(path)
		if err != nil {
			t.Fatal(err)
		}
		old, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		intended := session.FileState{Exists: true, Mode: 0o640, Size: int64(len(text)), Hash: fmt.Sprintf("%x", sha256.Sum256([]byte(text)))}
		record := session.FileCapture{Sequence: history.Next, Group: history.Next, Writer: writer, Generation: generation, Action: session.ID(), Kind: "host", Path: path, Before: before, Intended: &intended, Status: "pending"}
		if from != 0 {
			record.Kind, record.RestoreFrom, record.RestoreThrough = "restore", from, through
			history.Restore = &session.FileRestore{Action: record.Action, First: record.Sequence, Count: 1}
			history.Records = append(history.Records, record)
			history.Next++
		} else {
			history, err = appendCaptures(history, []session.FileCapture{record}, 1024, 16)
			if err != nil {
				t.Fatal(err)
			}
		}
		save()
		if history.Restore != nil {
			history.Restore.Applying = record.Sequence
			save()
		}

		outcome := target.replace(before, []byte(text), 0o640)
		if outcome.err != nil || !outcome.written {
			t.Fatalf("timeline write: %+v", outcome)
		}
		actual, err := os.ReadFile(path)
		if err != nil || string(actual) != text {
			t.Fatalf("physical text: %q, %v", actual, err)
		}
		now, err := os.Lstat(path)
		if err != nil || os.SameFile(old, now) || now.Mode().Perm() != 0o640 {
			t.Fatalf("physical replacement identity/mode: %v", err)
		}
		last := &history.Records[len(history.Records)-1]
		last.Status, last.After = "settled", &outcome.after
		if history.Restore != nil {
			history.Restore.Applying = 0
		}
		save()
		if history.Restore != nil {
			history.Restore = nil
			save()
		}
	}

	apply(first, "B\n", 0, 0)
	oldB, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer oldB.Close()
	apply(second, "C\n", 0, 0)
	apply(second, "B\n", 2, 2)
	oldInfo, err := oldB.Stat()
	if err != nil {
		t.Fatal(err)
	}
	restored, err := os.Lstat(path)
	if err != nil || os.SameFile(oldInfo, restored) {
		t.Fatalf("restoration reused historical identity: %v", err)
	}
	selected, conflicts, err := planRestore(history, restoreSelection{writer: writer, generation: second})
	if err != nil || len(selected) != 0 || len(conflicts) != 0 {
		t.Fatalf("repeated undo: %v, %v, %v", selected, conflicts, err)
	}

	apply(third, "D\n", 0, 0)
	for i, wanted := range []string{"A\n", "B\n", "C\n", "B\n"} {
		selected, conflicts, err := planRestore(history, restoreSelection{boundary: uint64(i + 1)})
		if err != nil || len(conflicts) != 0 || !reflect.DeepEqual(selected, []restorePath{{path: path, from: uint64(i + 1), through: 4}}) {
			t.Fatalf("boundary %d: %v, %v, %v", i+1, selected, conflicts, err)
		}
		if got := string(history.Records[selected[0].from-history.Low].Before.Data); got != wanted {
			t.Fatalf("boundary %d contents: %q, want %q", i+1, got, wanted)
		}
	}
	selected, _, err = planRestore(history, restoreSelection{boundary: 3})
	if err != nil {
		t.Fatal(err)
	}
	step := selected[0]
	apply(session.ID(), string(history.Records[step.from-history.Low].Before.Data), step.from, step.through)
	selected, conflicts, err = planRestore(history, restoreSelection{boundary: 4})
	if err != nil || len(conflicts) != 0 || !reflect.DeepEqual(selected, []restorePath{{path: path, from: 4, through: 5}}) || string(history.Records[3].Before.Data) != "B\n" {
		t.Fatalf("checkpoint after another restoration: %v, %v, %v", selected, conflicts, err)
	}
}

func TestRestoreSelection(t *testing.T) {
	writer, generation, foreign, otherTurn := session.ID(), session.ID(), session.ID(), session.ID()
	images := make([]session.FileImage, 7)
	for i, text := range []string{"A", "B", "C", "D", "C", "B", "E"} {
		images[i] = session.FileImage{Data: []byte(text), State: session.FileState{Exists: true, Mode: 0o640, Size: 1, Hash: fmt.Sprintf("%x", sha256.Sum256([]byte(text))), Device: 1, Inode: uint64(i + 1)}}
	}
	base := session.FileHistory{Version: 1, Root: session.ID(), Low: 1, Next: 7}
	for i := 0; i < 6; i++ {
		record := session.FileCapture{Sequence: uint64(i + 1), Group: uint64(i + 1), Writer: writer, Generation: generation, Action: session.ID(), Kind: "command", Path: "/project/a", Before: images[i], After: &images[i+1].State, Status: "settled"}
		if i == 1 || i == 4 {
			record.Writer, record.Generation = foreign, otherTurn
		}
		if i == 3 || i == 4 {
			record.Kind, record.RestoreFrom, record.RestoreThrough = "restore", 3, 3
			if i == 4 {
				record.RestoreFrom, record.RestoreThrough = 2, 4
			}
			intended := *record.After
			intended.Device, intended.Inode = 0, 0
			record.Intended = &intended
		}
		base.Records = append(base.Records, record)
	}

	for _, tc := range []struct {
		name      string
		count     int
		selection restoreSelection
		change    func(*session.FileHistory)
		wanted    []restorePath
		conflicts []string
		wantError bool
	}{
		{name: "own suffix", count: 3, selection: restoreSelection{writer: writer, generation: generation}, wanted: []restorePath{{"/project/a", 3, 3}}},
		{name: "own consumed", count: 4, selection: restoreSelection{writer: writer, generation: generation}},
		{name: "covered bridge", count: 4, selection: restoreSelection{writer: foreign, generation: otherTurn}, wanted: []restorePath{{"/project/a", 2, 4}}},
		{name: "no resurrection", count: 5, selection: restoreSelection{writer: writer, generation: generation}},
		{name: "new same turn capture", count: 6, selection: restoreSelection{writer: writer, generation: generation}, wanted: []restorePath{{"/project/a", 6, 6}}},
		{name: "checkpoint actor cutoff", count: 4, selection: restoreSelection{writer: writer, generation: generation}, change: func(h *session.FileHistory) {
			h.Records[3].Writer, h.Records[3].Generation = session.ID(), session.ID()
		}},
		{name: "other path not covered", count: 4, selection: restoreSelection{writer: foreign, generation: otherTurn}, change: func(h *session.FileHistory) {
			h.Records[1].Path = "/project/b"
			h.Records[2].Before = images[1]
			h.Records[3].RestoreFrom = 1
			intended, after := images[0].State, images[0].State
			intended.Device, intended.Inode, after.Inode = 0, 0, 5
			h.Records[3].Intended, h.Records[3].After = &intended, &after
		}, wanted: []restorePath{{"/project/b", 2, 2}}},
		{name: "active restoration", count: 4, selection: restoreSelection{boundary: 1}, change: func(h *session.FileHistory) {
			h.Records[3].Status, h.Records[3].After = "pending", nil
			h.Restore = &session.FileRestore{Action: h.Records[3].Action, First: 4, Count: 1, Applying: 4}
		}, wantError: true},
		{name: "low boundary", count: 3, selection: restoreSelection{boundary: 1}, wanted: []restorePath{{"/project/a", 1, 3}}},
		{name: "next boundary", count: 3, selection: restoreSelection{boundary: 4}},
		{name: "future boundary", count: 3, selection: restoreSelection{boundary: 5}, wantError: true},
		{name: "pruned boundary", count: 3, selection: restoreSelection{boundary: 1}, change: func(h *session.FileHistory) {
			h.Low, h.Records = 2, h.Records[1:]
		}, wantError: true},
		{name: "mixed selection", count: 3, selection: restoreSelection{boundary: 1, writer: writer, generation: generation}, wantError: true},
		{name: "missing turn", count: 3, selection: restoreSelection{writer: writer}, wantError: true},
		{name: "identity gap", count: 3, selection: restoreSelection{boundary: 1}, change: func(h *session.FileHistory) {
			h.Records[2].Before.State.Inode++
		}, conflicts: []string{"/project/a"}, wantError: true},
		{name: "gap preserves newer suffix", count: 3, selection: restoreSelection{writer: writer, generation: generation}, change: func(h *session.FileHistory) {
			h.Records[2].Before.State.Inode++
		}, wanted: []restorePath{{"/project/a", 3, 3}}},
		{name: "cancelled skipped", count: 3, selection: restoreSelection{boundary: 1}, change: func(h *session.FileHistory) {
			h.Records[2].Status, h.Records[2].After = "cancelled", nil
		}, wanted: []restorePath{{"/project/a", 1, 2}}},
		{name: "uncertain", count: 3, selection: restoreSelection{writer: writer, generation: generation}, change: func(h *session.FileHistory) {
			h.Records[2].Status = "uncertain"
		}, conflicts: []string{"/project/a"}},
		{name: "checkpoint all or none", count: 3, selection: restoreSelection{boundary: 1}, change: func(h *session.FileHistory) {
			h.Records[2].Path, h.Records[2].Status = "/project/z", "invalidated"
		}, conflicts: []string{"/project/z"}, wantError: true},
		{name: "undo partial", count: 3, selection: restoreSelection{writer: writer, generation: generation}, change: func(h *session.FileHistory) {
			h.Records[1].Path = "/project/b"
			h.Records[2].Path, h.Records[2].Status = "/project/z", "invalidated"
		}, wanted: []restorePath{{"/project/a", 1, 1}}, conflicts: []string{"/project/z"}},
		{name: "sorted paths", count: 3, selection: restoreSelection{boundary: 1}, change: func(h *session.FileHistory) {
			h.Records[0].Path, h.Records[1].Path, h.Records[2].Path = "/project/z", "/project/b", "/project/a"
		}, wanted: []restorePath{{"/project/a", 3, 3}, {"/project/b", 2, 2}, {"/project/z", 1, 1}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			history := base
			history.Records = append([]session.FileCapture(nil), base.Records[:tc.count]...)
			history.Next = uint64(tc.count + 1)
			if tc.change != nil {
				tc.change(&history)
			}
			storage := store.Store{Root: t.TempDir()}
			if err := storage.SaveFileHistory(history); err != nil {
				t.Fatalf("invalid fixture: %v", err)
			}
			before, err := json.Marshal(history)
			if err != nil {
				t.Fatal(err)
			}
			selected, conflicts, err := planRestore(history, tc.selection)
			if (err != nil) != tc.wantError || !reflect.DeepEqual(selected, tc.wanted) || !reflect.DeepEqual(conflicts, tc.conflicts) {
				t.Fatalf("selection: %v, conflicts=%v, err=%v", selected, conflicts, err)
			}
			after, err := json.Marshal(history)
			if err != nil || !bytes.Equal(before, after) {
				t.Fatalf("selection changed history: %v", err)
			}
		})
	}
}
