package ui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/session"
)

func TestCloseSettlesCapturedChangeWithoutPublication(t *testing.T) {
	for _, authorized := range []bool{false, true} {
		t.Run(map[bool]string{false: "prepared", true: "applied"}[authorized], func(t *testing.T) {
			a, seen := changing(t, "manual")
			path := filepath.Join(a.Directory, "notes.txt")
			if err := os.WriteFile(path, []byte("original"), 0640); err != nil {
				t.Fatal(err)
			}
			var beforeClose session.FileImage
			runCapturedChange(t, a, func(ctx context.Context, loop func(func() tea.Cmd), reply toolReplyMsg) error {
				loop(func() tea.Cmd { return a.startCapturedChange(reply, 16<<20, 128) })
				ready, err := captureReady(ctx, a)
				if err != nil {
					return err
				}
				if authorized {
					loop(func() tea.Cmd { return a.finishHistory(ready) })
					ready, err = captureReady(ctx, a)
					if err != nil {
						return err
					}
				}
				beforeClose, err = pinnedFileImage(path)
				if err != nil {
					return err
				}
				want := "original"
				if authorized {
					want = "assistant"
				}
				if string(beforeClose.Data) != want {
					return errors.New("file effect did not respect actor authorization")
				}
				loop(func() tea.Cmd { a.Close(); return nil })
				if len(ready.phase.result) != 0 {
					return errors.New("close left the worker result allocated")
				}
				return nil
			})

			history, err := a.Store.FileHistory(a.Session.ID)
			after, readErr := pinnedFileImage(path)
			status := "cancelled"
			if authorized {
				status = "settled"
			}
			if err != nil || readErr != nil || len(history.Records) != 1 || history.Records[0].Status != status || after.State != beforeClose.State || string(after.Data) != string(beforeClose.Data) || a.historyWork != nil || len(answers(a)) != 0 || len(seen) != 0 {
				t.Fatalf("close lost the capture or published its reply: %v/%v", err, readErr)
			}
		})
	}
}

func TestCloseSettlesCapturedCommandAtItsActualBoundary(t *testing.T) {
	for _, boundary := range []string{"prepared", "guarded", "finished", "observed"} {
		t.Run(boundary, func(t *testing.T) {
			a := capturedCommandFixture(t, "printf command > notes.txt")
			seen := modelCalls(a, func(string) string { return "unexpected" })
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			a.startCapturedCommand(*a.proposal, 16<<20, 128)
			ready, err := captureReady(ctx, a)
			if err != nil {
				t.Fatal(err)
			}
			if boundary != "prepared" {
				a.finishHistory(ready)
				ready, err = captureReady(ctx, a)
				if err != nil {
					t.Fatal(err)
				}
			}
			launched := boundary == "finished" || boundary == "observed"
			path := filepath.Join(a.Directory, "notes.txt")
			var commandState session.FileState
			if launched {
				id := a.historyWork.command.identity.action
				a.finishHistory(ready)
				if _, err := finished(ctx, a, id); err != nil {
					t.Fatal(err)
				}
				image, err := pinnedFileImage(path)
				if err != nil {
					t.Fatal(err)
				}
				commandState = image.State
				if boundary == "observed" {
					a.jobs.Close()
					a.startCapturedJob()
					ready, err = captureReady(ctx, a)
					if err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(path, []byte("external"), 0600); err != nil {
						t.Fatal(err)
					}
				}
			}
			before, err := pinnedFileImage(path)
			if err != nil {
				t.Fatal(err)
			}
			if !launched {
				_, err := a.history().Load(a.historyWork.command.proposal.launch.ID)
				if before.State.Exists || len(a.jobs.Snapshot()) != 0 || !errors.Is(err, os.ErrNotExist) {
					t.Fatal("command ran before actor authorization")
				}
			}
			a.Close()

			history, err := a.Store.FileHistory(a.Session.ID)
			after, readErr := pinnedFileImage(path)
			status := "cancelled"
			if launched {
				status = "settled"
			}
			if err != nil || readErr != nil || len(history.Records) != 1 || history.Records[0].Status != status || after.State != before.State || string(after.Data) != string(before.Data) || len(a.pendingRuns) != 0 || len(a.wrote) != 0 || len(seen) != 0 || a.historyWork != nil {
				t.Fatalf("close lost original command settlement or published it: %v/%v", err, readErr)
			}
			if launched && (history.Records[0].After == nil || *history.Records[0].After != commandState) {
				t.Fatal("close replaced the original command observation")
			}
		})
	}
}

func TestCloseAbandonsOnlyUnstartedUndoEffects(t *testing.T) {
	for _, boundary := range []string{"prepared", "first effect", "ambiguous"} {
		t.Run(boundary, func(t *testing.T) {
			a, _ := historyUndoFixture(t)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			a.startHistoryUndo(16<<20, 128)
			ready, err := captureReady(ctx, a)
			if err != nil {
				t.Fatal(err)
			}
			if boundary == "first effect" {
				a.finishHistory(ready)
				ready, err = captureReady(ctx, a)
				if err != nil {
					t.Fatal(err)
				}
			}
			if boundary == "ambiguous" {
				history, err := a.Store.FileHistory(a.Session.ID)
				if err != nil {
					t.Fatal(err)
				}
				history.Restore.Applying = history.Restore.First
				if err := a.Store.SaveFileHistory(history); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(history.Records[3].Path, []byte("unknown interrupted effect"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			before := make(map[string]session.FileState)
			for _, name := range []string{"a", "b"} {
				image, err := pinnedFileImage(filepath.Join(a.Directory, name))
				if err != nil {
					t.Fatal(err)
				}
				before[name] = image.State
			}
			a.Close()

			history, err := a.Store.FileHistory(a.Session.ID)
			if err != nil || (history.Restore != nil) != (boundary == "ambiguous") || len(history.Records) != 5 || len(a.Session.Messages) != 0 {
				t.Fatalf("close did not safely retire the original undo: %v", err)
			}
			if boundary == "ambiguous" && history.Restore.Applying != history.Restore.First {
				t.Fatal("close discarded ambiguous restore authority")
			}
			for index, record := range history.Records[3:] {
				status := "cancelled"
				if boundary == "first effect" && index == 0 {
					status = "settled"
				}
				if boundary == "ambiguous" {
					status = "pending"
				}
				image, err := pinnedFileImage(record.Path)
				if err != nil || record.Status != status || image.State != before[filepath.Base(record.Path)] {
					t.Fatal("close repeated a restore or lost a settled outcome")
				}
			}
		})
	}
}

func TestCloseRetainsEditorTextWithoutReplayingInput(t *testing.T) {
	for _, waiting := range []bool{false, true} {
		t.Run(map[bool]string{false: "prepared", true: "waiting"}[waiting], func(t *testing.T) {
			a, seen := changing(t, "manual")
			a.reading = true
			a.Config.Editor = []string{"sh", "-c", `printf 'recovery text' > "$1"`, "editor"}
			path := filepath.Join(a.Directory, "notes.txt")
			if err := os.WriteFile(path, []byte("original"), 0600); err != nil {
				t.Fatal(err)
			}
			first := a.edit("file", "", path, -1)
			a.dispatchKeys(queuedKeysMsg{Owner: a.keyOwner(), Keys: []tea.KeyMsg{{Type: tea.KeyRunes, Runes: []rune("queued input"), Paste: true}}})
			if waiting {
				child := begin(t, a, conversationSpec{Prompt: "hold history", Label: "history owner"})
				a.within(child, func() tea.Cmd { a.cancelAdmission(); return nil })
			}
			var edit editedMsg
			var completion *editorCompletion
			runCapturedEditor(t, a, first, func(ctx context.Context, loop func(func() tea.Cmd), edits <-chan editedMsg) error {
				select {
				case edit = <-edits:
				case <-ctx.Done():
					return ctx.Err()
				}
				if _, err := captureReady(ctx, a); err != nil {
					return err
				}
				var problem error
				loop(func() tea.Cmd {
					operation := a.historyWork
					if waiting {
						operation = a.pendingFileEdit
					}
					if operation == nil || operation.file == nil || operation.file.editor == nil || len(operation.file.editor.pending) != 1 {
						problem = errors.New("real completed editor did not retain its queued input")
						return nil
					}
					completion = operation.file.editor
					a.Close()
					return nil
				})
				return problem
			})

			data, err := os.ReadFile(path)
			recovery, readErr := os.ReadFile(edit.File.Path)
			if err != nil || readErr != nil || string(data) != "original" || string(recovery) != "recovery text" || !completion.origin.invalid || len(completion.pending) != 0 || a.Prompt.String() != "" || a.pendingFileEdit != nil || a.historyWork != nil || len(seen) != 0 {
				t.Fatalf("close replayed input or lost editor recovery: %v/%v", err, readErr)
			}
		})
	}
}
