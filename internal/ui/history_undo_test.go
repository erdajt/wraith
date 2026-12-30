package ui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/runner"
	"github.com/erdajt/wraith/internal/session"
)

func historyUndoFixture(t *testing.T) (*App, session.FileHistory) {
	t.Helper()
	a := fixture(t)
	a.Directory = t.TempDir()
	a.Config.Terminal.Directory = a.Directory
	a.Session.Directory, a.Session.FileHistory = a.Directory, a.Session.ID
	a.reading, a.loading = true, true
	history := session.FileHistory{Version: 1, Root: a.Session.ID, Low: 1, Next: 1}
	generation := session.ID()
	for _, name := range []string{"older", "a", "b"} {
		path := filepath.Join(a.Directory, name)
		if err := os.WriteFile(path, []byte("original"), 0o640); err != nil {
			t.Fatal(err)
		}
		before, err := pinnedFileImage(path)
		if err != nil {
			t.Fatal(err)
		}
		change := fileChange{Path: path, target: path, before: before, Content: "assistant"}
		request := captureRequest{writer: a.Session.ID, generation: generation, action: session.ID(), kind: "host"}
		var identity captureIdentity
		history, identity, err = prepareCapturedChange(history, change, request, 16<<20, 128)
		if err != nil {
			t.Fatal(err)
		}
		if err := a.Store.SaveFileHistory(history); err != nil {
			t.Fatal(err)
		}
		mutation, progress, err := applyCapturedChange(t.Context(), a.Store, &history, identity, change)
		if err != nil || progress != nil || mutation.err != nil || !mutation.written {
			t.Fatalf("actual captured file effect: %+v %v", mutation, err)
		}
		if name == "older" {
			generation = session.ID()
		}
	}
	if err := a.Store.Save(a.Session); err != nil {
		t.Fatal(err)
	}
	return a, history
}

// takeBack puts the files of the last recorded turn back, as a package asks for it.
func takeBack(a *App) tea.Cmd {
	return a.startHistoryUndo(a.Config.Execution.FileHistoryBytes, a.Config.Execution.FileHistoryRecords)
}

func TestHistoryUndoLatestTurnAndRepeat(t *testing.T) {
	for _, variant := range []string{"restored", "cancelled latest", "partial conflict"} {
		t.Run(variant, func(t *testing.T) {
			a, history := historyUndoFixture(t)
			if variant == "cancelled latest" {
				path := filepath.Join(a.Directory, "cancelled")
				request := captureRequest{writer: a.Session.ID, generation: session.ID(), action: session.ID(), kind: "host"}
				candidate, identity, err := prepareCapturedChange(history, fileChange{target: path, Content: "not written"}, request, 16<<20, 128)
				if err != nil {
					t.Fatal(err)
				}
				if err := saveCaptureProgress(a.Store, &candidate, captureProgress{identity: identity, outcomes: []captureOutcome{{status: "cancelled"}}}); err != nil {
					t.Fatal(err)
				}
			}
			if variant == "partial conflict" {
				if err := os.WriteFile(filepath.Join(a.Directory, "b"), []byte("external"), 0o640); err != nil {
					t.Fatal(err)
				}
			}
			seen := modelCalls(a, func(string) string { return "unexpected" })
			runWorkspace(t, a, a.startHistoryUndo(16<<20, 128), func(ctx context.Context, loop func(func() tea.Cmd)) error {
				active := true
				for active {
					ready, err := captureReady(ctx, a, loop)
					if err != nil {
						return err
					}
					loop(func() tea.Cmd {
						cmd := a.finishHistory(ready)
						a.finishHistory(ready)
						active = a.historyWork != nil
						return cmd
					})
				}
				return nil
			})
			saved, err := a.Store.FileHistory(a.Session.ID)
			if err != nil || saved.Restore != nil || len(seen) != 0 {
				t.Fatalf("undo did not complete locally: %v", err)
			}
			if variant == "partial conflict" && (len(a.Session.Messages) != 1 || a.notice != "files restored: a · changed again since: b") {
				t.Fatalf("partial conflict feedback lost actual outcomes: %q", a.notice)
			}
			for _, name := range []string{"older", "a", "b"} {
				data, err := os.ReadFile(filepath.Join(a.Directory, name))
				want := "original"
				if name == "older" || variant == "cancelled latest" {
					want = "assistant"
				}
				if name == "b" && variant == "partial conflict" {
					want = "external"
				}
				if err != nil || string(data) != want {
					t.Fatalf("%s = %q, want %q: %v", name, data, want, err)
				}
			}
			before, err := pinnedFileImage(filepath.Join(a.Directory, "a"))
			if err != nil {
				t.Fatal(err)
			}
			messages := len(a.Session.Messages)
			runWorkspace(t, a, a.startHistoryUndo(16<<20, 128), func(ctx context.Context, loop func(func() tea.Cmd)) error {
				ready, err := captureReady(ctx, a, loop)
				if err == nil {
					loop(func() tea.Cmd { return a.finishHistory(ready) })
				}
				return err
			})
			after, err := pinnedFileImage(filepath.Join(a.Directory, "a"))
			second, loadErr := a.Store.FileHistory(a.Session.ID)
			if err != nil || loadErr != nil || after.State != before.State || second.Next != saved.Next || a.historyWork != nil || len(a.Session.Messages) != messages {
				t.Fatalf("repeated undo rewrote or selected older work: %v/%v", err, loadErr)
			}
		})
	}
}

func TestHistoryUndoRevokesAtReplacementOrNewWriter(t *testing.T) {
	for _, boundary := range []string{"resume preparation", "resume first effect", "command first effect"} {
		t.Run(boundary, func(t *testing.T) {
			a, _ := historyUndoFixture(t)
			root := a.Session.ID
			var notice string
			runWorkspace(t, a, a.startHistoryUndo(16<<20, 128), func(ctx context.Context, loop func(func() tea.Cmd)) error {
				ready, err := captureReady(ctx, a, loop)
				if err != nil {
					return err
				}
				if boundary != "resume preparation" {
					loop(func() tea.Cmd { return a.finishHistory(ready) })
					ready, err = captureReady(ctx, a, loop)
					if err != nil {
						return err
					}
				}
				loop(func() tea.Cmd {
					if strings.HasPrefix(boundary, "resume") {
						a.resume(root)
						notice = a.notice
					} else {
						record := runner.Record{ID: session.ID(), Session: session.ID(), Shell: "/bin/sh", Command: "sleep 30", Background: true, Detached: true}
						err = a.jobs.Start(ctx, record, time.Minute)
					}
					return a.finishHistory(ready)
				})
				if err != nil {
					return err
				}
				ready, err = captureReady(ctx, a, loop)
				if err == nil {
					loop(func() tea.Cmd { return a.finishHistory(ready) })
				}
				return err
			})
			history, err := a.Store.FileHistory(root)
			want := "settled"
			if boundary == "resume preparation" {
				want = "cancelled"
			}
			if err != nil || a.historyWork != nil || history.Restore != nil || history.Records[3].Status != want || history.Records[4].Status != "cancelled" {
				t.Fatalf("replacement/new writer lost original cancellation: %+v %v", history, err)
			}
			data, err := os.ReadFile(filepath.Join(a.Directory, "b"))
			if err != nil || string(data) != "assistant" {
				t.Fatal("second effect ran after authorization was lost")
			}
			if strings.HasPrefix(boundary, "resume") && (a.notice != notice || len(a.Session.Messages) != 0 || a.generation != "") {
				t.Fatal("old undo published into the same-ID resumed conversation")
			}
			if boundary == "command first effect" && (len(a.Session.Messages) != 1 || !strings.Contains(a.notice, "undo stopped")) {
				t.Fatal("partial abandonment claimed normal completion")
			}
		})
	}
}

// TestFailedUndoLetsGoOfAConversationThatIsGone leaves saved work to file recovery and holds only what is unsaved.
func TestFailedUndoLetsGoOfAConversationThatIsGone(t *testing.T) {
	for _, scenario := range []string{"uncertain write", "earlier restoration", "restore over earlier restoration", "unsaved outcome"} {
		t.Run(scenario, func(t *testing.T) {
			if scenario == "unsaved outcome" && os.Geteuid() == 0 {
				t.Skip("permission failure requires an unprivileged user")
			}
			var a *App
			failing := "apply"
			if strings.HasSuffix(scenario, "earlier restoration") {
				a, _ = restoreRecoveryFixture(t)
				failing = "prepare"
			} else {
				a, _ = historyUndoFixture(t)
			}
			root, directory := a.Session.ID, filepath.Join(a.Store.Root, "file-history")
			t.Cleanup(func() { os.Chmod(directory, 0o700) })
			a.Session.Title = "parser work"
			other := a.Session.Clone()
			other.ID, other.Title, other.FileHistory = session.ID(), "elsewhere", ""
			if err := errors.Join(a.Store.Save(a.Session), a.Store.Save(other)); err != nil {
				t.Fatal(err)
			}

			name, start := "undo", a.startHistoryUndo
			if scenario == "restore over earlier restoration" {
				name = "restore"
				start = func(maxBytes, maxRecords int) tea.Cmd {
					return a.startRestoration(restoreSelection{boundary: 2}, nil, maxBytes, maxRecords)
				}
			}
			var held session.FileHistory
			runWorkspace(t, a, start(16<<20, 128), func(ctx context.Context, loop func(func() tea.Cmd)) error {
				for resumed := false; ; {
					ready, err := captureReady(ctx, a, loop)
					if err != nil {
						return err
					}
					done := false
					loop(func() tea.Cmd {
						if scenario == "unsaved outcome" && ready.phase.kind == "prepare" {
							err = os.Chmod(directory, 0o500)
						}
						if ready.phase.kind == failing && !resumed {
							resumed = true
							if scenario == "uncertain write" {
								result := <-ready.phase.result
								first := &result.history.Records[result.history.Restore.First-result.history.Low]
								first.Status, first.After = "uncertain", nil
								err = a.Store.SaveFileHistory(*result.history)
								ready.phase.result <- historyResult{undo: result.undo, err: errors.New("the write could not be confirmed")}
							}
							var readErr error
							held, readErr = a.Store.FileHistory(root)
							a.resume(other.ID)
							err = errors.Join(err, readErr)
						}
						if err != nil {
							return nil
						}

						cmd := a.finishHistory(ready)
						if scenario == "unsaved outcome" && a.historyWork != nil && a.historyWork.phase == nil {
							if a.historyWork.undo.progress == nil {
								err = errors.New("the unsaved outcome was dropped")
								return nil
							}
							if a.startCompact(); a.notice != historyUnresolved {
								err = errors.New("compaction did not point to the held outcome: " + a.notice)
								return nil
							}
							err = os.Chmod(directory, 0o700)
							return a.retryHistoryUndo()
						}
						done = a.historyWork == nil
						return cmd
					})
					if done || err != nil {
						return err
					}
				}
			})

			history, err := a.Store.FileHistory(root)
			if err != nil {
				t.Fatal(err)
			}
			if scenario == "unsaved outcome" {
				if history.Restore != nil || history.Records[3].Status != "cancelled" {
					t.Fatalf("the unsaved outcome was not settled: %+v", history.Restore)
				}
				return
			}
			if a.Session.ID != other.ID || !reflect.DeepEqual(history, held) || a.notice != name+` stopped in "parser work" · open it with /resume, then check /file-recovery` {
				t.Fatalf("letting go changed saved history or did not say so: %q", a.notice)
			}
			a.resume(root)
			runWorkspace(t, a, a.openHistoryRecovery(), func(ctx context.Context, loop func(func() tea.Cmd)) error {
				ready, err := captureReady(ctx, a, loop)
				if err == nil {
					loop(func() tea.Cmd { return a.finishHistory(ready) })
				}
				return err
			})
			if a.popup == nil || !slices.ContainsFunc(a.popup.Items, func(entry item) bool { return entry.Value == "restore-adopt" }) {
				t.Fatalf("file recovery did not offer to settle it: %q", a.notice)
			}
		})
	}
}

// TestRestorationToAPromptIsAllOrNothing puts back every file captured since the boundary, or touches none.
// a later failure keeps what was already restored.
func TestRestorationToAPromptIsAllOrNothing(t *testing.T) {
	for _, scenario := range []string{"restored", "prompt after first effect", "resume after first effect", "failure after resume", "changed file", "nothing since", "nothing since after resume"} {
		t.Run(scenario, func(t *testing.T) {
			a, original := historyUndoFixture(t)
			root := a.Session.ID
			boundary := original.Records[1].Sequence
			want := map[string]string{"older": "assistant", "a": "original", "b": "original"}
			switch scenario {
			case "changed file":
				if err := os.WriteFile(filepath.Join(a.Directory, "b"), []byte("external"), 0o640); err != nil {
					t.Fatal(err)
				}
				want["a"], want["b"] = "assistant", "external"
			case "failure after resume":
				want["b"] = "external"
			case "nothing since", "nothing since after resume":
				boundary = original.Next
				want["a"], want["b"] = "assistant", "assistant"
			}

			interrupted, notice := false, ""
			runWorkspace(t, a, a.startRestoration(restoreSelection{boundary: boundary}, nil, 16<<20, 128), func(ctx context.Context, loop func(func() tea.Cmd)) error {
				for {
					ready, err := captureReady(ctx, a, loop)
					if err != nil {
						return err
					}
					done := false
					loop(func() tea.Cmd {
						if scenario == "nothing since after resume" {
							a.resume(root)
						}
						if ready.phase.kind == "apply" && !interrupted {
							interrupted = true
							switch scenario {
							case "restored":
								if a.quit(); !strings.Contains(a.notice, "being restored") {
									err = errors.New("quit did not wait for the files: " + a.notice)
								}
								a.pendingPrompt = "too long to send"
								if a.startCompact(); a.busy || a.pendingPrompt != "" || !strings.Contains(a.notice, "being restored") {
									err = errors.New("compaction did not wait for the files: " + a.notice)
								}
							case "prompt after first effect":
								a.loading = false
								a.Prompt.Set("next prompt")
								if a.submit(); a.undoQuiescent() {
									err = errors.New("the prompt was not waiting: " + a.notice)
								}
							case "failure after resume":
								err = os.WriteFile(filepath.Join(a.Directory, "b"), []byte("external"), 0o640)
								fallthrough
							case "resume after first effect":
								if a.resume(root); a.undoOwnerCurrent(a.historyWork) {
									err = errors.New("the conversation was not replaced: " + a.notice)
								}
							}
							if err != nil {
								return nil
							}
						}

						cmd := a.finishHistory(ready)
						done = a.historyWork == nil || a.historyWork.undo == nil
						notice = a.notice
						return cmd
					})
					if done || err != nil {
						return err
					}
				}
			})

			history, err := a.Store.FileHistory(root)
			if err != nil || history.Restore != nil {
				t.Fatalf("the restoration did not settle: %v %+v", err, history.Restore)
			}
			for name, content := range want {
				if data, err := os.ReadFile(filepath.Join(a.Directory, name)); err != nil || string(data) != content {
					t.Errorf("%s holds %q, want %q: %v", name, data, content, err)
				}
			}
			said := map[string]string{
				"restored":                   "files restored: a, b",
				"prompt after first effect":  "files restored: a, b",
				"resume after first effect":  "files restored: a, b",
				"failure after resume":       "file restore stopped · restored: a · kept as is: b",
				"changed file":               "no files restored · cannot safely put back: b",
				"nothing since":              "no recorded file changes since that prompt",
				"nothing since after resume": "no recorded file changes since that prompt",
			}[scenario]
			if notice != said || (history.Next != original.Next) == (scenario == "changed file" || strings.HasPrefix(scenario, "nothing since")) {
				t.Fatalf("unexpected outcome: reserved %d, %q, want %q", history.Next-original.Next, notice, said)
			}
		})
	}
}

func TestHistoryUndoWaitsForUnknownWriterAndRetainsChangedTarget(t *testing.T) {
	a, _ := historyUndoFixture(t)
	id := running(t, a, session.ID(), true)
	if a.startHistoryUndo(16<<20, 128) != nil || a.historyWork != nil {
		t.Fatal("zero-output detached job did not block undo")
	}
	a.jobs.Stop(id, "user")
	a.jobs.Close()
	path := filepath.Join(a.Directory, "b")
	runWorkspace(t, a, a.startHistoryUndo(16<<20, 128), func(ctx context.Context, loop func(func() tea.Cmd)) error {
		for phase := range 3 {
			ready, err := captureReady(ctx, a, loop)
			if err != nil {
				return err
			}
			if phase == 1 {
				if err := os.WriteFile(path, []byte("external"), 0o640); err != nil {
					return err
				}
			}
			loop(func() tea.Cmd { return a.finishHistory(ready) })
		}
		var problem error
		loop(func() tea.Cmd {
			if a.historyWork == nil || a.historyWork.phase != nil || a.historyWork.undo.warning == nil || len(a.Session.Messages) != 0 {
				problem = errors.New("changed target escaped its unresolved undo obligation")
			}
			return a.abandonHistoryUndo()
		})
		if problem != nil {
			return problem
		}
		ready, err := captureReady(ctx, a, loop)
		if err == nil {
			loop(func() tea.Cmd { return a.finishHistory(ready) })
		}
		return err
	})
	history, err := a.Store.FileHistory(a.Session.ID)
	data, readErr := os.ReadFile(path)
	if err != nil || readErr != nil || string(data) != "external" || history.Restore != nil || history.Records[3].Status != "settled" || history.Records[4].Status != "cancelled" || !strings.Contains(a.notice, "undo stopped") {
		t.Fatalf("explicit abandonment lost partial truth: %+v %v/%v", history, err, readErr)
	}
}

func TestHistoryUndoRetainsFailedSelectionAndQueuedInput(t *testing.T) {
	a, original := historyUndoFixture(t)
	a.loading, a.busy = false, true
	a.Prompt.Text = []rune("accepted next prompt")
	a.submit()
	a.busy = false
	if len(a.queued) != 1 || a.admission != nil || a.startHistoryUndo(16<<20, 128) != nil || a.historyWork != nil {
		t.Fatal("accepted queue without admission did not block undo")
	}
	a.cancelInput()
	a.loading = true
	runWorkspace(t, a, a.startHistoryUndo(16<<20, 1), func(ctx context.Context, loop func(func() tea.Cmd)) error {
		ready, err := captureReady(ctx, a, loop)
		if err != nil {
			return err
		}
		var problem error
		loop(func() tea.Cmd {
			a.finishHistory(ready)
			operation := a.historyWork
			if operation == nil || operation.phase != nil || operation.undo.finish.count != 0 || operation.undo.request.selection.generation != original.Records[2].Generation {
				problem = errors.New("failed preparation lost its original undo selection")
				return nil
			}
			return a.retryHistoryUndo()
		})
		if problem != nil {
			return problem
		}
		ready, err = captureReady(ctx, a, loop)
		if err == nil {
			loop(func() tea.Cmd {
				a.finishHistory(ready)
				return a.abandonHistoryUndo()
			})
		}
		return err
	})
	history, err := a.Store.FileHistory(a.Session.ID)
	current, readErr := pinnedFileImage(original.Records[2].Path)
	if err != nil || readErr != nil || a.historyWork != nil || history.Next != original.Next || current.State != *original.Records[2].After {
		t.Fatalf("failed-preparation abandonment reserved or changed files: %v/%v", err, readErr)
	}
}

// TestHistoryUndoRecoversFromAReservationThatWasNeverSaved frees file history without touching a file.
func TestHistoryUndoRecoversFromAReservationThatWasNeverSaved(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permission failure requires an unprivileged user")
	}
	a, original := historyUndoFixture(t)
	directory := filepath.Join(a.Store.Root, "file-history")
	if err := os.Chmod(directory, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(directory, 0o700) })

	runWorkspace(t, a, a.startHistoryUndo(16<<20, 128), func(ctx context.Context, loop func(func() tea.Cmd)) error {
		ready, err := captureReady(ctx, a, loop)
		if err != nil {
			return err
		}
		loop(func() tea.Cmd {
			a.finishHistory(ready)
			if a.historyWork == nil || a.historyWork.undo.finish.count == 0 {
				err = errors.New("the refused save did not leave a reservation in memory")
				return nil
			}
			return a.openHistoryRecovery()
		})
		if err != nil {
			return err
		}
		ready, err = captureReady(ctx, a, loop)
		if err == nil {
			loop(func() tea.Cmd { return a.finishHistory(ready) })
		}
		return err
	})

	history, err := a.Store.FileHistory(a.Session.ID)
	current, readErr := pinnedFileImage(original.Records[2].Path)
	if err != nil || readErr != nil || a.historyWork != nil || history.Next != original.Next || current.State != *original.Records[2].After {
		t.Fatalf("the unsaved reservation still holds file history or changed files: %q %v/%v", a.notice, err, readErr)
	}
}

// TestHistoryUndoRecoversWhenItsFinishedSaveReportedAnError lets go although a restored file was edited since.
func TestHistoryUndoRecoversWhenItsFinishedSaveReportedAnError(t *testing.T) {
	a, original := historyUndoFixture(t)
	path := original.Records[2].Path

	runWorkspace(t, a, a.startHistoryUndo(16<<20, 128), func(ctx context.Context, loop func(func() tea.Cmd)) error {
		for kind := ""; kind != "finish"; {
			ready, err := captureReady(ctx, a, loop)
			if err != nil {
				return err
			}
			kind = ready.phase.kind
			loop(func() tea.Cmd {
				if kind != "finish" {
					return a.finishHistory(ready)
				}
				result := <-ready.phase.result
				result.err = errors.New("save acknowledgment interrupted")
				ready.phase.result <- result
				a.finishHistory(ready)
				if err = os.WriteFile(path, []byte("edited since"), 0o640); err != nil {
					return nil
				}
				return a.openHistoryRecovery()
			})
			if err != nil {
				return err
			}
		}
		ready, err := captureReady(ctx, a, loop)
		if err == nil {
			loop(func() tea.Cmd { return a.finishHistory(ready) })
		}
		return err
	})

	history, err := a.Store.FileHistory(a.Session.ID)
	data, readErr := os.ReadFile(path)
	if err != nil || readErr != nil || a.historyWork != nil || history.Restore != nil || string(data) != "edited since" {
		t.Fatalf("a finished undo still holds file history or replaced an edit: %q %v/%v", a.notice, err, readErr)
	}
}

func TestHistoryUndoRefusesReplacedReservation(t *testing.T) {
	a, initial := historyUndoFixture(t)
	runWorkspace(t, a, a.startHistoryUndo(16<<20, 128), func(ctx context.Context, loop func(func() tea.Cmd)) error {
		ready, err := captureReady(ctx, a, loop)
		if err != nil {
			return err
		}
		var operation *historyOperation
		loop(func() tea.Cmd {
			operation = a.historyWork
			result := <-ready.phase.result
			result.err = errors.New("reservation acknowledgment interrupted")
			ready.phase.result <- result
			return a.finishHistory(ready)
		})
		history, err := a.Store.FileHistory(initial.Root)
		if err != nil {
			return err
		}
		for i := 3; i < len(history.Records); i++ {
			history.Records[i].Status = "cancelled"
		}
		history.Restore = nil
		if err := a.Store.SaveFileHistory(history); err != nil {
			return err
		}
		loop(a.abandonHistoryUndo)
		ready, err = captureReady(ctx, a, loop)
		if err != nil {
			return err
		}
		loop(func() tea.Cmd {
			a.finishHistory(ready)
			if a.historyWork != operation || operation.phase != nil || !strings.Contains(a.notice, "boundary") || len(a.Session.Messages) != 0 {
				err = errors.New("advanced completed authority was treated as absent reservation")
			}
			return nil
		})
		return err
	})
	current, err := pinnedFileImage(initial.Records[1].Path)
	if err != nil || current.State != *initial.Records[1].After {
		t.Fatalf("conflicting reservation changed files: %v", err)
	}
}

// TestUndoStoresAFailedResultFirst keeps a result whose save failed from landing after the undo, and lets one that
// just arrived wait for it, because storing that one would wake the assistant and refuse the undo.
func TestUndoStoresAFailedResultFirst(t *testing.T) {
	for _, failed := range []bool{true, false} {
		a, _ := historyUndoFixture(t)
		a.loading, a.generation, a.agentStopped = false, session.ID(), failed
		r := runner.Record{ID: session.ID(), Session: a.Session.ID, Generation: a.generation, Agent: true, ShareOutput: true, Command: "make", Status: "completed", Finished: time.Now()}
		a.pendingRuns[r.ID] = r
		if failed {
			a.pause()
		}
		a.startHistoryUndo(16<<20, 128)
		if a.historyWork == nil || slices.Contains(a.Session.DeliveredRuns, r.ID) != failed {
			t.Fatalf("failed=%t: the undo and the finished result are out of order: %q", failed, a.notice)
		}
	}
}

// abandonHistoryUndo gives a stopped restoration up.
func (a *App) abandonHistoryUndo() tea.Cmd {
	if operation := a.historyWork; operation != nil && operation.undo != nil && operation.phase == nil {
		operation.undo.finish.abandon = true
		if operation.undo.finish.count == 0 {
			if !a.retireHistory(operation) {
				return nil
			}
			a.publishHistoryUndo(operation, &undoRestoreResult{})
			return a.advanceHistory()
		}
		if operation.undo.progress == nil && operation.undo.retry != "prepare" {
			operation.undo.retry = "finish"
		}
		return a.retryHistoryUndo()
	}
	return nil
}
