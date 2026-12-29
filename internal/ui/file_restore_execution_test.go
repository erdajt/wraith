package ui

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/store"
)

func restoreExecutionFixture(t *testing.T, current string, mode os.FileMode) (store.Store, session.FileHistory) {
	t.Helper()
	directory := t.TempDir()
	paths := []string{filepath.Join(directory, "a"), filepath.Join(directory, "b")}
	if err := os.WriteFile(paths[0], []byte("old\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	original, err := session.ObserveFile(paths[0])
	if err != nil {
		t.Fatal(err)
	}
	if current == "" {
		if err := os.Remove(paths[0]); err != nil {
			t.Fatal(err)
		}
	} else {
		if err := os.WriteFile(paths[0], []byte(current), mode); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(paths[0], mode); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(paths[1], []byte("created\n"), 0o640); err != nil {
		t.Fatal(err)
	}

	history := session.FileHistory{Version: 1, Root: session.ID(), Low: 1, Next: 3}
	writer, generation := session.ID(), session.ID()
	for i, path := range paths {
		after, err := session.ObserveFile(path)
		if err != nil {
			t.Fatal(err)
		}
		record := session.FileCapture{Sequence: uint64(i + 1), Group: 1, Writer: writer, Generation: generation, Action: session.ID(), Kind: "command", Path: path, After: &after.State, Status: "settled"}
		if i == 0 {
			record.Before = original
		}
		history.Records = append(history.Records, record)
	}
	request := restoreRequest{selection: restoreSelection{boundary: 1}, writer: session.ID(), generation: session.ID(), action: session.ID()}
	history, conflicts, err := prepareRestore(t.Context(), history, request, 1024, 16)
	if err != nil || len(conflicts) != 0 {
		t.Fatalf("reserve execution: %v, %v", conflicts, err)
	}
	storage := store.Store{Root: filepath.Join(directory, "private")}
	if err := storage.SaveFileHistory(history); err != nil {
		t.Fatal(err)
	}
	return storage, history
}

func TestRestoreExecution(t *testing.T) {
	for _, tc := range []struct {
		name, current string
		mode          os.FileMode
	}{{"replace", "new\n", 0o644}, {"no-op", "old\n", 0o600}, {"mode only", "old\n", 0o644}, {"recreate", "", 0}} {
		t.Run(tc.name, func(t *testing.T) {
			storage, history := restoreExecutionFixture(t, tc.current, tc.mode)
			a, b := history.Records[0].Path, history.Records[1].Path
			before, err := os.Lstat(a)
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				t.Fatal(err)
			}
			action := history.Restore.Action
			for step := 0; step < 2; step++ {
				progress, err := applyRestore(t.Context(), storage, &history)
				if err != nil || progress != nil {
					t.Fatalf("step %d: receipt=%+v, err=%v", step, progress, err)
				}
				loaded, err := storage.FileHistory(history.Root)
				if err != nil || !reflect.DeepEqual(loaded, history) || history.Restore == nil || history.Restore.Action != action || history.Restore.First != 3 || history.Restore.Count != 2 || history.Restore.Applying != 0 || history.Next != 5 {
					t.Fatalf("step %d lost durable fixed progress: %v", step, err)
				}
				history = loaded
				if history.Records[2+step].Status != "settled" {
					t.Fatal("step did not settle its effect")
				}
				contents, err := os.ReadFile(a)
				if err != nil || string(contents) != "old\n" {
					t.Fatalf("restored contents: %q, %v", contents, err)
				}
				after, err := os.Lstat(a)
				if err != nil || after.Mode().Perm() != 0o600 {
					t.Fatalf("restored permissions: %v", err)
				}
				if before != nil && os.SameFile(before, after) != (tc.name == "no-op") {
					t.Fatal("restoration did not distinguish no-op from replacement")
				}
				if tc.name == "no-op" && *history.Records[2].After != history.Records[2].Before.State {
					t.Fatal("no-op lost the observed identity")
				}
				if step == 0 {
					contents, err := os.ReadFile(b)
					if err != nil || string(contents) != "created\n" || history.Records[3].Status != "pending" {
						t.Fatalf("first step touched the second target: %q, %v", contents, err)
					}
				} else if _, err := os.Lstat(b); !errors.Is(err, os.ErrNotExist) || *history.Records[3].After != (session.FileState{}) {
					t.Fatalf("captured creation was not removed: %v", err)
				}
			}
			if progress, err := applyRestore(t.Context(), storage, &history); err != nil || progress != nil || history.Restore == nil || history.Next != 5 {
				t.Fatalf("exhausted execution changed completion authority: %v", err)
			}
		})
	}
}

func TestRestoreExecutionRefusal(t *testing.T) {
	for _, name := range []string{"cancelled", "same bytes different inode", "applying save"} {
		t.Run(name, func(t *testing.T) {
			storage, history := restoreExecutionFixture(t, "new\n", 0o644)
			path := history.Records[0].Path
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if name == "cancelled" {
				cancel()
			}
			if name == "same bytes different inode" {
				other := path + ".other"
				if err := os.WriteFile(other, []byte("new\n"), 0o644); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(other, path); err != nil {
					t.Fatal(err)
				}
			}
			stored := filepath.Join(storage.Root, "file-history", history.Root+".json.gz")
			if name == "applying save" {
				if err := os.Rename(stored, stored+".saved"); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(stored, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			before, err := session.ObserveFile(path)
			if err != nil {
				t.Fatal(err)
			}
			progress, err := applyRestore(ctx, storage, &history)
			if err == nil || (progress != nil) != (name == "applying save") || name == "cancelled" && !errors.Is(err, context.Canceled) {
				t.Fatalf("refusal: receipt=%+v, err=%v", progress, err)
			}
			after, err := session.ObserveFile(path)
			if err != nil || !reflect.DeepEqual(after, before) {
				t.Fatalf("refusal changed the target: %v", err)
			}
			if progress != nil {
				if err := os.Remove(stored); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(stored+".saved", stored); err != nil {
					t.Fatal(err)
				}
				history, err = storage.FileHistory(history.Root)
				if err != nil {
					t.Fatal(err)
				}
				if err := saveRestoreProgress(storage, &history, *progress); err != nil || history.Records[2].Status != "pending" || history.Restore.Applying != 0 {
					t.Fatalf("no-effect reconciliation: %v", err)
				}
			}
		})
	}
}

func TestRestoreProgressOwnership(t *testing.T) {
	storage, base := restoreExecutionFixture(t, "new\n", 0o644)
	if progress, err := applyRestore(t.Context(), storage, &base); err != nil || progress != nil {
		t.Fatalf("first effect: %v", err)
	}
	for _, name := range []string{"wrong root", "wrong action", "later sequence", "later applying", "different identity", "uncertain downgrade", "exact replay"} {
		t.Run(name, func(t *testing.T) {
			history := base
			history.Records = append([]session.FileCapture(nil), base.Records...)
			intent := *base.Restore
			history.Restore = &intent
			progress := restoreProgress{root: history.Root, action: intent.Action, sequence: 3, prior: "pending", status: "settled", after: base.Records[2].After}
			switch name {
			case "wrong root":
				progress.root = session.ID()
			case "wrong action":
				progress.action = session.ID()
			case "later sequence":
				history.Records[2].Status, history.Records[2].After = "pending", nil
				progress.sequence, progress.status, progress.after = 4, "pending", nil
			case "later applying":
				intent.Applying = 4
			case "different identity":
				after := *progress.after
				after.Inode++
				progress.after = &after
			case "uncertain downgrade":
				history.Records[2].Status, history.Records[2].After = "uncertain", nil
				progress.status, progress.after = "pending", nil
			}
			if err := storage.SaveFileHistory(history); err != nil {
				t.Fatal(err)
			}
			before, err := json.Marshal(history)
			if err != nil {
				t.Fatal(err)
			}
			err = saveRestoreProgress(storage, &history, progress)
			if (err == nil) != (name == "exact replay") {
				t.Fatalf("receipt result: %v", err)
			}
			after, err := json.Marshal(history)
			if err != nil || string(after) != string(before) {
				t.Fatalf("receipt changed authority: %v", err)
			}
			loaded, err := storage.FileHistory(history.Root)
			if err != nil || !reflect.DeepEqual(loaded, history) {
				t.Fatalf("receipt changed saved authority: %v", err)
			}
		})
	}
}
