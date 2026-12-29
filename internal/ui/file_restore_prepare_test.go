package ui

import (
	"bytes"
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

func TestPrepareRestore(t *testing.T) {
	for _, name := range []string{"exact capacity", "byte refusal", "record refusal", "checkpoint conflict", "partial undo", "known absence", "symlink parent", "missing parent", "cancelled"} {
		t.Run(name, func(t *testing.T) {
			directory := t.TempDir()
			work := filepath.Join(directory, "work")
			if err := os.Mkdir(work, 0o700); err != nil {
				t.Fatal(err)
			}
			a, b, prefix := filepath.Join(work, "a"), filepath.Join(work, "b"), filepath.Join(work, "prefix")
			images := make([]session.FileImage, 3)
			for i, entry := range []struct{ path, text string }{{prefix, "x"}, {b, "original!\n"}, {a, ""}} {
				if i != 2 {
					if err := os.WriteFile(entry.path, []byte(entry.text), 0o640); err != nil {
						t.Fatal(err)
					}
				}
				image, err := session.ObserveFile(entry.path)
				if err != nil {
					t.Fatal(err)
				}
				images[i] = image
			}
			if err := os.WriteFile(a, []byte("created\n"), 0o640); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(b, []byte("b\n"), 0o640); err != nil {
				t.Fatal(err)
			}
			if name == "known absence" {
				if err := os.Remove(b); err != nil {
					t.Fatal(err)
				}
			}

			writer, generation := session.ID(), session.ID()
			history := session.FileHistory{Version: 1, Root: session.ID(), Low: 1, Next: 4}
			for i, path := range []string{prefix, b, a} {
				after, err := session.ObserveFile(path)
				if err != nil {
					t.Fatal(err)
				}
				record := session.FileCapture{Sequence: uint64(i + 1), Group: 2, Writer: writer, Generation: generation, Action: session.ID(), Kind: "command", Path: path, Before: images[i], After: &after.State, Status: "settled"}
				if i == 0 {
					record.Group, record.Generation = 1, session.ID()
				}
				history.Records = append(history.Records, record)
			}
			storage := store.Store{Root: filepath.Join(directory, "private")}
			if err := storage.SaveFileHistory(history); err != nil {
				t.Fatal(err)
			}
			storedPath := filepath.Join(storage.Root, "file-history", history.Root+".json.gz")
			stored, err := os.ReadFile(storedPath)
			if err != nil {
				t.Fatal(err)
			}
			input, err := json.Marshal(history)
			if err != nil {
				t.Fatal(err)
			}

			request := restoreRequest{selection: restoreSelection{boundary: 2}, writer: session.ID(), generation: session.ID(), action: session.ID()}
			maxBytes, maxRecords, count := 20, 4, 2
			var conflicts []string
			wantError := false
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			switch name {
			case "byte refusal":
				maxBytes, wantError = 19, true
			case "record refusal":
				maxRecords, wantError = 3, true
			case "checkpoint conflict", "partial undo":
				if err := os.Chmod(b, 0o600); err != nil {
					t.Fatal(err)
				}
				conflicts, wantError = []string{b}, true
				if name == "partial undo" {
					request.selection = restoreSelection{writer: writer, generation: generation}
					count, wantError = 1, false
				}
			case "symlink parent", "missing parent":
				if err := os.Rename(work, work+"-retained"); err != nil {
					t.Fatal(err)
				}
				if name == "symlink parent" {
					if err := os.Symlink(work+"-retained", work); err != nil {
						t.Fatal(err)
					}
				}
				conflicts, wantError = []string{a}, true
			case "cancelled":
				cancel()
				wantError = true
			}
			var before []session.FileImage
			for _, path := range []string{a, b} {
				image, err := session.ObserveFile(path)
				if err != nil {
					t.Fatal(err)
				}
				before = append(before, image)
			}

			candidate, left, err := prepareRestore(ctx, history, request, maxBytes, maxRecords)
			if (err != nil) != wantError || !reflect.DeepEqual(left, conflicts) || name == "cancelled" && !errors.Is(err, context.Canceled) {
				t.Fatalf("preparation: conflicts=%v, err=%v", left, err)
			}
			if name == "missing parent" {
				if _, err := os.Lstat(work); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("preparation created the missing parent: %v", err)
				}
			}
			unchanged, readErr := os.ReadFile(storedPath)
			if readErr != nil || !bytes.Equal(unchanged, stored) {
				t.Fatalf("preparation wrote history: %v", readErr)
			}
			afterInput, marshalErr := json.Marshal(history)
			if marshalErr != nil || !bytes.Equal(afterInput, input) {
				t.Fatalf("preparation changed input: %v", marshalErr)
			}
			for i, path := range []string{a, b} {
				after, err := session.ObserveFile(path)
				if err != nil || !reflect.DeepEqual(after, before[i]) {
					t.Fatalf("preparation changed target %s: %v", path, err)
				}
			}
			if wantError {
				if !reflect.DeepEqual(candidate, history) {
					t.Fatal("refused preparation returned partial authority")
				}
				return
			}

			if candidate.Next != 4+uint64(count) || candidate.Restore == nil || candidate.Restore.First != 4 || candidate.Restore.Count != count || candidate.Restore.Action != request.action {
				t.Fatal("preparation lost the complete fixed intent")
			}
			if count == 2 && candidate.Low != 2 {
				t.Fatal("preparation did not prune the unrelated complete prefix")
			}
			effects := candidate.Records[len(candidate.Records)-count:]
			for _, effect := range effects {
				if effect.Writer != request.writer || effect.Generation != request.generation || effect.Action != request.action || effect.Group != 4 {
					t.Fatal("prepared effect lost the fixed request ownership")
				}
			}
			if effects[0].Intended == nil || *effects[0].Intended != (session.FileState{}) || effects[0].RestoreFrom != 3 {
				t.Fatal("captured creation lost its removal target")
			}
			if count == 2 && (effects[1].RestoreFrom != 2 || effects[1].Intended.Hash != images[1].State.Hash || effects[1].Before.State != before[1].State) {
				t.Fatal("replacement or recreation lost its source/baseline")
			}
			if err := storage.SaveFileHistory(candidate); err != nil {
				t.Fatal(err)
			}
			loaded, err := storage.FileHistory(history.Root)
			if err != nil || !reflect.DeepEqual(loaded, candidate) {
				t.Fatalf("prepared authority round trip: %v", err)
			}
		})
	}
}
