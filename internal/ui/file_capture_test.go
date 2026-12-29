package ui

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/store"
)

func capturedChangeFixture(t *testing.T, create bool) (store.Store, session.FileHistory, fileChange, captureRequest) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "notes")
	if !create {
		if err := os.WriteFile(path, []byte("original\n"), 0o640); err != nil {
			t.Fatal(err)
		}
	}
	before, err := session.ObserveFile(path)
	if err != nil {
		t.Fatal(err)
	}
	history := session.FileHistory{Version: 1, Root: session.ID(), Low: 1, Next: 1}
	change := fileChange{Path: path, target: path, before: before, Content: "assistant\n"}
	request := captureRequest{writer: history.Root, generation: session.ID(), action: session.ID(), kind: "host"}
	return store.Store{Root: t.TempDir()}, history, change, request
}

func TestCapturedFileEffects(t *testing.T) {
	for _, name := range []string{"replace", "create", "cancel", "changed baseline"} {
		t.Run(name, func(t *testing.T) {
			storage, history, change, request := capturedChangeFixture(t, name == "create")
			history, identity, err := prepareCapturedChange(history, change, request, 1024, 16)
			if err != nil {
				t.Fatal(err)
			}
			if err := storage.SaveFileHistory(history); err != nil {
				t.Fatal(err)
			}
			current, err := session.ObserveFile(change.target)
			if err != nil || current.State != change.before.State || history.Records[0].Status != "pending" {
				t.Fatal("reservation changed the target before authorization")
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if name == "cancel" {
				cancel()
			}
			if name == "changed baseline" {
				if err := os.WriteFile(change.target, []byte("external\n"), 0o640); err != nil {
					t.Fatal(err)
				}
			}
			mutation, receipt, err := applyCapturedChange(ctx, storage, &history, identity, change)
			success := name == "replace" || name == "create"
			if err != nil || receipt != nil || mutation.written != success || (mutation.err == nil) != success {
				t.Fatalf("effect=%+v receipt=%+v persistence=%v", mutation, receipt, err)
			}
			saved, err := storage.FileHistory(history.Root)
			if err != nil || !reflect.DeepEqual(saved, history) || string(saved.Records[0].Before.Data) != string(change.before.Data) {
				t.Fatalf("capture lost its original image or outcome: %v", err)
			}
			current, err = session.ObserveFile(change.target)
			want := "assistant\n"
			mode := uint32(0o640)
			if name == "create" {
				mode = 0o644
			}
			if name == "cancel" {
				want = "original\n"
			}
			if name == "changed baseline" {
				want = "external\n"
			}
			if err != nil || string(current.Data) != want || current.State.Mode != mode || success && (saved.Records[0].Status != "settled" || *saved.Records[0].After != current.State) || !success && saved.Records[0].Status != "cancelled" {
				t.Fatalf("unexpected actual target or durable outcome: %+v, %v", current, err)
			}
			if _, _, err := applyCapturedChange(t.Context(), storage, &history, identity, change); err == nil {
				t.Fatal("terminal capture could execute again")
			}
			progress := captureProgress{identity: identity, outcomes: []captureOutcome{{status: saved.Records[0].Status, after: saved.Records[0].After}}}
			if err := saveCaptureProgress(storage, &history, progress); err != nil {
				t.Fatal(err)
			}
			if success {
				conflict := *progress.outcomes[0].after
				conflict.Inode++
				progress.outcomes[0].after = &conflict
				if err := saveCaptureProgress(storage, &history, progress); err == nil || *history.Records[0].After != current.State {
					t.Fatal("a conflicting terminal identity replaced the verified outcome")
				}
			}
			repeated, err := session.ObserveFile(change.target)
			if err != nil || repeated.State != current.State || history.Next != 2 {
				t.Fatal("metadata reconciliation repeated a physical effect")
			}
		})
	}
}

func TestCapturedChangeRefusesDifferentContent(t *testing.T) {
	storage, history, change, request := capturedChangeFixture(t, false)
	history, identity, err := prepareCapturedChange(history, change, request, 1024, 16)
	if err != nil {
		t.Fatal(err)
	}
	if err := storage.SaveFileHistory(history); err != nil {
		t.Fatal(err)
	}
	reserved, err := storage.FileHistory(history.Root)
	if err != nil {
		t.Fatal(err)
	}
	change.Content = "different request\n"
	mutation, receipt, err := applyCapturedChange(t.Context(), storage, &history, identity, change)
	if err == nil || mutation.written || mutation.err != nil || receipt != nil || !reflect.DeepEqual(history, reserved) {
		t.Fatal("a changed request affected its saved reservation")
	}

	current, err := session.ObserveFile(change.target)
	if err != nil || current.State != change.before.State || string(current.Data) != "original\n" {
		t.Fatal("a changed request modified the project file")
	}
	saved, err := storage.FileHistory(history.Root)
	if err != nil || !reflect.DeepEqual(saved, reserved) || saved.Records[0].Status != "pending" {
		t.Fatal("a changed request modified the durable pending capture")
	}
}

func TestCapturedEditorInterventionBlocksEarlierUndo(t *testing.T) {
	for _, cancelEditor := range []bool{false, true} {
		t.Run(map[bool]string{false: "written", true: "cancelled"}[cancelEditor], func(t *testing.T) {
			storage, history, change, request := capturedChangeFixture(t, false)
			history, identity, err := prepareCapturedChange(history, change, request, 1024, 16)
			if err != nil {
				t.Fatal(err)
			}
			if err := storage.SaveFileHistory(history); err != nil {
				t.Fatal(err)
			}
			if mutation, receipt, err := applyCapturedChange(t.Context(), storage, &history, identity, change); mutation.err != nil || receipt != nil || err != nil {
				t.Fatalf("host effect: %+v, %+v, %v", mutation, receipt, err)
			}
			change.before, err = session.ObserveFile(change.target)
			if err != nil {
				t.Fatal(err)
			}
			editor := captureRequest{writer: request.writer, generation: session.ID(), action: session.ID(), kind: "editor", group: 1}
			if _, _, err := prepareCapturedChange(history, change, editor, 1024, 16); err == nil {
				t.Fatal("unchanged editor reserved a barrier")
			}
			change.Content = "original\n"
			history, identity, err = prepareCapturedChange(history, change, editor, 1024, 16)
			if err != nil || history.Records[1].Group != 2 {
				t.Fatalf("editor reservation: %v", err)
			}
			if err := storage.SaveFileHistory(history); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if cancelEditor {
				cancel()
			}
			mutation, receipt, err := applyCapturedChange(ctx, storage, &history, identity, change)
			if err != nil || receipt != nil || mutation.written == cancelEditor {
				t.Fatalf("editor effect: %+v, %+v, %v", mutation, receipt, err)
			}
			history, err = storage.FileHistory(history.Root)
			if err != nil {
				t.Fatal(err)
			}
			paths, conflicts, err := planRestore(history, restoreSelection{writer: request.writer, generation: request.generation})
			if err != nil || cancelEditor && !slices.Equal(paths, []restorePath{{change.target, 1, 1}}) || !cancelEditor && (len(paths) != 0 || !slices.Equal(conflicts, []string{change.target}) || history.Records[1].Status != "invalidated") {
				t.Fatalf("editor barrier selection: %v, %v, %v", paths, conflicts, err)
			}
			paths, conflicts, err = planRestore(history, restoreSelection{writer: editor.writer, generation: editor.generation})
			if err != nil || len(paths) != 0 || len(conflicts) != 0 {
				t.Fatal("editor intervention became original assistant work")
			}
			if !cancelEditor {
				if _, _, err := planRestore(history, restoreSelection{boundary: 1}); err == nil {
					t.Fatal("checkpoint restoration crossed the user's editor write")
				}
			}
		})
	}
}

func TestCaptureRangeAndProgress(t *testing.T) {
	for _, name := range []string{"late progress", "wrong root", "wrong writer", "wrong generation", "wrong action", "partial range", "wrong count", "duplicate path", "invalid second", "uncertain", "group reuse", "action reuse"} {
		t.Run(name, func(t *testing.T) {
			storage := store.Store{Root: t.TempDir()}
			identity := captureIdentity{root: session.ID(), writer: session.ID(), generation: session.ID(), action: session.ID(), first: 5, count: 2}
			history := session.FileHistory{Version: 1, Root: identity.root, Low: 5, Next: 8}
			for i := uint64(5); i < 8; i++ {
				action, group := identity.action, uint64(3)
				if i == 7 {
					action, group = session.ID(), 7
				}
				history.Records = append(history.Records, session.FileCapture{Sequence: i, Group: group, Writer: identity.writer, Generation: identity.generation, Action: action, Kind: "command", Path: filepath.Join(t.TempDir(), "target"), Status: "pending"})
			}
			if name == "uncertain" {
				history.Records[0].Status = "uncertain"
			}
			if name == "duplicate path" {
				history.Records[1].Path = history.Records[0].Path
			}
			if name == "group reuse" || name == "action reuse" {
				request := captureRequest{writer: identity.writer, generation: identity.generation, action: session.ID(), kind: "host", group: 7}
				if name == "action reuse" {
					request.action = identity.action
				}
				change := fileChange{target: filepath.Join(t.TempDir(), "new"), Content: "text"}
				candidate, _, err := prepareCapturedChange(history, change, request, 1024, 16)
				if name == "action reuse" && err == nil || name == "group reuse" && (err != nil || candidate.Records[3].Group != 3) {
					t.Fatalf("reservation identity/group: %v", err)
				}
				return
			}
			if err := storage.SaveFileHistory(history); err != nil {
				t.Fatal(err)
			}
			original, err := storage.FileHistory(history.Root)
			if err != nil {
				t.Fatal(err)
			}
			progress := captureProgress{identity: identity, outcomes: []captureOutcome{{status: "settled", after: &session.FileState{}}, {status: "cancelled"}}}
			switch name {
			case "wrong root":
				progress.identity.root = session.ID()
			case "wrong writer":
				progress.identity.writer = session.ID()
			case "wrong generation":
				progress.identity.generation = session.ID()
			case "wrong action":
				progress.identity.action = session.ID()
			case "partial range":
				progress.identity.first, progress.identity.count = 6, 1
				progress.outcomes = progress.outcomes[1:]
			case "wrong count":
				progress.outcomes = progress.outcomes[:1]
			case "invalid second":
				progress.outcomes[1] = captureOutcome{status: "settled", after: &session.FileState{Exists: true}}
			}
			err = saveCaptureProgress(storage, &history, progress)
			if (err == nil) != (name == "late progress") {
				t.Fatalf("progress result: %v", err)
			}
			if name == "late progress" && (history.Records[0].Status != "settled" || history.Records[0].After == nil || history.Records[1].Status != "cancelled" || history.Records[2].Status != "pending" || history.Next != 8) {
				t.Fatal("late settlement changed the wrong range or left its outcomes pending")
			}
			loaded, err := storage.FileHistory(history.Root)
			if err != nil || !reflect.DeepEqual(loaded, history) || name != "late progress" && !reflect.DeepEqual(history, original) {
				t.Fatalf("rejected outcome partially changed history: %v", err)
			}
		})
	}
}
