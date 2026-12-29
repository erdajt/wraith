package ui

import (
	"context"
	"errors"
	"os"
	"reflect"
	"testing"

	"github.com/erdajt/wraith/internal/session"
)

func TestRestoreRecovery(t *testing.T) {
	for _, name := range []string{"retry applying", "retry uncertain", "adopt existing", "adopt absence", "cancelled", "later decision"} {
		t.Run(name, func(t *testing.T) {
			storage, history := restoreExecutionFixture(t, "new\n", 0o644)
			sequence := uint64(3)
			if name == "adopt absence" {
				if progress, err := applyRestore(t.Context(), storage, &history); err != nil || progress != nil {
					t.Fatalf("first effect: %v", err)
				}
				sequence = 4
			}
			record := &history.Records[sequence-history.Low]
			record.Status = "uncertain"
			if name == "retry applying" {
				record.Status, history.Restore.Applying = "pending", sequence
			}
			path := record.Path
			if name == "adopt existing" {
				if err := os.WriteFile(path+".external", []byte("old\n"), 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(path+".external", path); err != nil {
					t.Fatal(err)
				}
			} else if name == "adopt absence" {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			}
			if err := storage.SaveFileHistory(history); err != nil {
				t.Fatal(err)
			}
			root := history.Root
			history = session.FileHistory{}
			history, err := storage.FileHistory(root)
			if err != nil {
				t.Fatal(err)
			}
			before, err := session.ObserveFile(path)
			if err != nil {
				t.Fatal(err)
			}
			decision := restoreResolution{root: root, action: history.Restore.Action, sequence: sequence}
			finish := restoreFinish{root: root, action: history.Restore.Action, first: 3, count: 2, abandon: true}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if name == "cancelled" {
				cancel()
			} else if name == "later decision" {
				decision.sequence = 4
			}
			progress, err := resolveRestore(ctx, storage, &history, decision)
			retry := name == "retry applying" || name == "retry uncertain"
			if (err == nil) != retry || progress != nil || name == "cancelled" && !errors.Is(err, context.Canceled) {
				t.Fatalf("explicit retry: receipt=%+v, err=%v", progress, err)
			}
			loaded, loadErr := storage.FileHistory(root)
			if loadErr != nil || !reflect.DeepEqual(loaded, history) {
				t.Fatalf("recovery changed unsaved authority: %v", loadErr)
			}
			after, err := session.ObserveFile(path)
			if err != nil || !reflect.DeepEqual(after, before) {
				t.Fatalf("metadata recovery changed the target: %v", err)
			}
			if retry {
				if history.Restore.Applying != 0 || history.Records[2].Status != "pending" || history.Records[2].After != nil {
					t.Fatal("retry did not durably reauthorize the same pending effect")
				}
				if progress, err := applyRestore(t.Context(), storage, &history); err != nil || progress != nil {
					t.Fatalf("separately authorized effect: %v", err)
				}
				contents, err := os.ReadFile(path)
				if err != nil || string(contents) != "old\n" {
					t.Fatalf("explicit retry contents: %q, %v", contents, err)
				}
				return
			}
			if name == "cancelled" || name == "later decision" {
				return
			}

			decision.adopt = true
			if progress, err := resolveRestore(t.Context(), storage, &history, decision); err != nil || progress != nil || history.Records[sequence-history.Low].Status != "invalidated" || *history.Records[sequence-history.Low].After != before.State {
				t.Fatalf("explicit adoption: %v", err)
			}
			if progress, err := resolveRestore(t.Context(), storage, &history, decision); err == nil || progress != nil {
				t.Fatal("repeated adoption moved to another effect")
			}
			if err := finishRestore(t.Context(), storage, &history, finish); err != nil {
				t.Fatal(err)
			}
			selected, conflicts, err := planRestore(history, restoreSelection{boundary: 1})
			if err == nil || len(selected) != 0 || !reflect.DeepEqual(conflicts, []string{path}) {
				t.Fatalf("adoption fabricated restorable lineage: %v, %v, %v", selected, conflicts, err)
			}
		})
	}
}

func TestRestoreFinish(t *testing.T) {
	for _, name := range []string{"complete", "abandon pending", "applying", "uncertain", "external change", "cancelled", "wrong root", "wrong action", "wrong suffix", "pruned suffix", "newer suffix", "cancelled effect", "invalidated effect"} {
		t.Run(name, func(t *testing.T) {
			storage, history := restoreExecutionFixture(t, "new\n", 0o644)
			paths := []string{history.Records[0].Path, history.Records[1].Path}
			finish := restoreFinish{root: history.Root, action: history.Restore.Action, first: 3, count: 2}
			steps := 2
			if name == "abandon pending" || name == "applying" || name == "uncertain" {
				steps, finish.abandon = 1, true
			} else if name == "cancelled effect" || name == "invalidated effect" {
				steps = 1
			}
			for i := 0; i < steps; i++ {
				if progress, err := applyRestore(t.Context(), storage, &history); err != nil || progress != nil {
					t.Fatalf("effect %d: %v", i, err)
				}
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			switch name {
			case "applying":
				history.Restore.Applying = 4
			case "uncertain":
				history.Records[3].Status = "uncertain"
			case "external change":
				if err := os.WriteFile(history.Records[0].Path, []byte("external\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			case "cancelled":
				cancel()
			case "wrong root":
				finish.root = session.ID()
			case "wrong action":
				finish.action = session.ID()
			case "wrong suffix":
				finish.first, finish.count = 4, 1
			case "pruned suffix", "newer suffix", "cancelled effect":
				clear := finish
				clear.abandon = name == "cancelled effect"
				if err := finishRestore(t.Context(), storage, &history, clear); err != nil {
					t.Fatal(err)
				}
				if name == "pruned suffix" {
					history.Low, history.Records = 4, history.Records[3:]
				} else if name == "newer suffix" {
					image, err := session.ObserveFile(paths[0])
					if err != nil {
						t.Fatal(err)
					}
					record := session.FileCapture{Sequence: 5, Group: 5, Writer: session.ID(), Generation: session.ID(), Action: session.ID(), Kind: "command", Path: paths[0], Before: image, Status: "cancelled"}
					history.Records = append(history.Records, record)
					history.Next = 6
				}
			case "invalidated effect":
				decision := restoreResolution{root: history.Root, action: history.Restore.Action, sequence: 4, adopt: true}
				if progress, err := resolveRestore(t.Context(), storage, &history, decision); err != nil || progress != nil {
					t.Fatalf("adopt final row: %v", err)
				}
			}
			if err := storage.SaveFileHistory(history); err != nil {
				t.Fatal(err)
			}
			before, err := storage.FileHistory(history.Root)
			if err != nil {
				t.Fatal(err)
			}
			images := make([]session.FileImage, 2)
			for i := range images {
				images[i], err = session.ObserveFile(paths[i])
				if err != nil {
					t.Fatal(err)
				}
			}
			err = finishRestore(ctx, storage, &history, finish)
			success := name == "complete" || name == "abandon pending"
			if (err == nil) != success || name == "cancelled" && !errors.Is(err, context.Canceled) {
				t.Fatalf("completion: %v", err)
			}
			if !success && !reflect.DeepEqual(history, before) {
				t.Fatal("refused completion changed authority")
			}
			if name == "external change" || name == "cancelled effect" || name == "invalidated effect" {
				finish.abandon = true
				if err := finishRestore(t.Context(), storage, &history, finish); err != nil {
					t.Fatalf("explicit abandonment of completed effects: %v", err)
				}
				success = true
			}
			loaded, err := storage.FileHistory(history.Root)
			if err != nil || !reflect.DeepEqual(loaded, history) || success && history.Restore != nil {
				t.Fatalf("durable completion: %v", err)
			}
			if name == "abandon pending" && (history.Records[2].Status != "settled" || history.Records[3].Status != "cancelled") {
				t.Fatal("abandonment lost settled work or did not cancel only unstarted work")
			}
			if success {
				if err := finishRestore(t.Context(), storage, &history, finish); err != nil {
					t.Fatalf("same completion receipt after visible clear: %v", err)
				}
			}
			for i, image := range images {
				after, err := session.ObserveFile(paths[i])
				if err != nil || !reflect.DeepEqual(after, image) {
					t.Fatalf("completion changed a project file: %v", err)
				}
			}
		})
	}
}
