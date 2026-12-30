package ui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/session"
)

// runCapturedChange keeps real worker notifications under the test's actor-controlled delivery.
func runCapturedChange(t *testing.T, a *App, work func(context.Context, func(func() tea.Cmd), toolReplyMsg) error) {
	t.Helper()
	a.reading = true
	a.loading = a.mode() != "manual"
	runWorkspace(t, a, put(a, "notes.txt", "assistant"), func(ctx context.Context, loop func(func() tea.Cmd)) error {
		var reply toolReplyMsg
		select {
		case message := <-a.events:
			var ok bool
			reply, ok = message.(toolReplyMsg)
			if !ok {
				return errors.New("expected the actual Lua tool reply")
			}
		case <-ctx.Done():
			return ctx.Err()
		}
		var err error
		loop(func() tea.Cmd {
			a.finishCall(reply)
			if !reply.change.prepared {
				err = a.prepareChange(reply.change)
			}
			a.loading = false
			return nil
		})
		if err != nil {
			return err
		}
		return work(ctx, loop, reply)
	})
}

// captureReady waits until work on file history is ready to be taken up, and leaves the taking up to the test.
func captureReady(ctx context.Context, a *App) (historyReadyMsg, error) {
	for {
		select {
		case message := <-a.events:
			if ready, ok := message.(historyReadyMsg); ok {
				return ready, nil
			}
			_, next := a.Update(message)
			perform(a, next)
		case <-ctx.Done():
			return historyReadyMsg{}, ctx.Err()
		}
	}
}

func TestCapturedChangePublishesOnceAfterDurableOutcome(t *testing.T) {
	a, seen := changing(t, "manual")
	var prepared, applied historyReadyMsg
	var frozen bool
	runCapturedChange(t, a, func(ctx context.Context, loop func(func() tea.Cmd), reply toolReplyMsg) error {
		loop(func() tea.Cmd { return a.changeAction("apply") })
		var err error
		prepared, err = captureReady(ctx, a)
		if err != nil {
			return err
		}
		loop(func() tea.Cmd {
			a.Config.Execution.Mode = "auto"
			a.cancelAdmission()
			a.finishCall(reply)
			a.changeEdited("must not replace the frozen change")
			frozen = reply.change.Content == "assistant" && a.historyWork == prepared.operation
			a.finishHistory(prepared)
			return a.finishHistory(prepared)
		})
		applied, err = captureReady(ctx, a)
		if err != nil {
			return err
		}
		loop(func() tea.Cmd { return a.finishHistory(applied) })
		return sent(ctx, seen, "wrote notes.txt")
	})

	history, err := a.Store.FileHistory(a.Session.ID)
	saved, saveErr := a.Store.Load(a.Session.ID)
	data, readErr := os.ReadFile(filepath.Join(a.Directory, "notes.txt"))
	if err != nil || saveErr != nil || readErr != nil || string(data) != "assistant" || !frozen || a.historyWork != nil || saved.FileHistory != a.Session.ID || len(answers(a)) != 1 || len(history.Records) != 1 || history.Records[0].Status != "settled" {
		t.Fatalf("capture did not settle once: history=%+v errors=%v/%v/%v frozen=%v", history, err, saveErr, readErr, frozen)
	}
	if err := os.WriteFile(filepath.Join(a.Directory, "notes.txt"), []byte("external"), 0o600); err != nil {
		t.Fatal(err)
	}
	a.finishHistory(prepared)
	a.finishHistory(applied)
	data, _ = os.ReadFile(filepath.Join(a.Directory, "notes.txt"))
	if string(data) != "external" || len(answers(a)) != 1 {
		t.Fatal("duplicate notification repeated the write or reply")
	}
}

func TestCapturedChangeCancellationTracksAuthorization(t *testing.T) {
	for _, boundary := range []string{"permission changed", "declined preparation", "context after write", "declined after write", "modify after write"} {
		t.Run(boundary, func(t *testing.T) {
			mode := "manual"
			if boundary == "permission changed" {
				mode = "auto"
			}
			a, seen := changing(t, mode)
			authorized := strings.Contains(boundary, "after write")
			runCapturedChange(t, a, func(ctx context.Context, loop func(func() tea.Cmd), reply toolReplyMsg) error {
				loop(func() tea.Cmd {
					if mode == "auto" {
						return a.finishCall(reply)
					}
					return a.changeAction("apply")
				})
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
				loop(func() tea.Cmd {
					switch boundary {
					case "permission changed":
						a.Config.Execution.Mode = "manual"
					case "context after write":
						a.plugins = nil
						a.reconcileCall()
					case "modify after write":
						a.changeAction("modify")
					default:
						a.declineChange()
					}
					return a.finishHistory(ready)
				})
				if !authorized {
					ready, err = captureReady(ctx, a)
					if err != nil {
						return err
					}
					loop(func() tea.Cmd { return a.finishHistory(ready) })
				}
				return nil
			})

			history, err := a.Store.FileHistory(a.Session.ID)
			data, readErr := os.ReadFile(filepath.Join(a.Directory, "notes.txt"))
			want := "cancelled"
			if authorized {
				want = "settled"
			}
			if err != nil || len(history.Records) != 1 || history.Records[0].Status != want || a.historyWork != nil || a.made() != nil || len(answers(a)) != 0 || len(seen) != 0 {
				t.Fatalf("cancelled caller escaped settlement: history=%+v err=%v notice=%q", history, err, a.notice)
			}
			if authorized && (readErr != nil || string(data) != "assistant") || !authorized && !errors.Is(readErr, os.ErrNotExist) {
				t.Fatalf("wrong physical outcome: %q %v", data, readErr)
			}
			if authorized {
				for _, message := range a.Session.Messages {
					if strings.Contains(message.Content, "nothing was shared or changed") || strings.Contains(message.Content, "file was not changed") {
						t.Fatalf("false no-effect notice after write: %s", message.Content)
					}
				}
			}
		})
	}
}

func TestCapturedChangeReservationSaveRetryKeepsOriginalAction(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("directory permissions do not deny root writes")
	}
	for _, revoke := range []bool{false, true} {
		t.Run(map[bool]string{false: "retry", true: "revoke absent reservation"}[revoke], func(t *testing.T) {
			a, seen := changing(t, "manual")
			root := a.Session.ID
			if err := a.Store.SaveFileHistory(session.FileHistory{Version: 1, Root: root, Low: 1, Next: 1}); err != nil {
				t.Fatal(err)
			}
			a.Session.FileHistory = root
			if err := a.Store.Save(a.Session); err != nil {
				t.Fatal(err)
			}
			directory := filepath.Join(a.Store.Root, "file-history")
			if err := os.Chmod(directory, 0o500); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { os.Chmod(directory, 0o700) })

			var action string
			var retained bool
			runCapturedChange(t, a, func(ctx context.Context, loop func(func() tea.Cmd), reply toolReplyMsg) error {
				loop(func() tea.Cmd {
					cmd := a.changeAction("apply")
					a.Config.Execution.FileHistoryBytes, a.Config.Execution.FileHistoryRecords = 1, 1
					action = a.historyWork.file.request.action
					return cmd
				})
				ready, err := captureReady(ctx, a)
				if err != nil {
					return err
				}
				loop(func() tea.Cmd {
					a.finishHistory(ready)
					retained = a.historyWork == ready.operation && a.historyWork.phase == nil && a.historyWork.file.identity.count == 1 && a.historyWork.file.maxBytes == 16<<20 && a.historyWork.file.maxRecords == 128
					if revoke {
						a.declineChange()
					}
					return nil
				})
				if !retained {
					return errors.New("did not reach reservation Save failure")
				}
				if err := os.Chmod(directory, 0o700); err != nil {
					return err
				}
				loop(a.retryCapturedChange)
				ready, err = captureReady(ctx, a)
				if err != nil {
					return err
				}
				loop(func() tea.Cmd { return a.finishHistory(ready) })
				if revoke {
					return nil
				}
				ready, err = captureReady(ctx, a)
				if err != nil {
					return err
				}
				loop(func() tea.Cmd { return a.finishHistory(ready) })
				return sent(ctx, seen, "wrote notes.txt")
			})

			history, err := a.Store.FileHistory(root)
			if err != nil || a.historyWork != nil || !retained {
				t.Fatalf("reservation retry failed: %v", err)
			}
			if revoke {
				_, err := os.Stat(filepath.Join(a.Directory, "notes.txt"))
				if len(history.Records) != 0 || !errors.Is(err, os.ErrNotExist) || len(seen) != 0 {
					t.Fatal("revoked absent action reserved or wrote again")
				}
			} else if len(history.Records) != 1 || history.Records[0].Action != action || history.Records[0].Status != "settled" {
				t.Fatalf("retry changed original action: %+v", history)
			}
		})
	}
}

func TestCapturedChangeLoadFailureReleasesWithoutReservation(t *testing.T) {
	a, seen := changing(t, "manual")
	directory := filepath.Join(a.Store.Root, "file-history")
	if err := os.MkdirAll(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, a.Session.ID+".json.gz"), []byte("broken history"), 0o600); err != nil {
		t.Fatal(err)
	}
	runCapturedChange(t, a, func(ctx context.Context, loop func(func() tea.Cmd), reply toolReplyMsg) error {
		loop(func() tea.Cmd { return a.changeAction("apply") })
		ready, err := captureReady(ctx, a)
		if err != nil {
			return err
		}
		loop(func() tea.Cmd {
			a.loading = true
			a.finishHistory(ready)
			if a.historyWork != nil || a.made() == nil || a.made().result == nil || a.made().result.change != nil || a.made().result.evidence.Error == "" {
				err = errors.New("loading discarded the retained failure reply")
			}
			a.loading = false
			return a.runCall()
		})
		if err != nil {
			return err
		}
		return sent(ctx, seen, "gzip")
	})
	_, err := os.Stat(filepath.Join(a.Directory, "notes.txt"))
	if a.historyWork != nil || !errors.Is(err, os.ErrNotExist) || len(answers(a)) != 1 || answers(a)[0].Evidence.Error == "" {
		t.Fatal("pre-reservation load failure held an obligation or wrote the file")
	}
}

func TestCapturedChangeWaitsForWriterReferenceSave(t *testing.T) {
	a, seen := changing(t, "manual")
	var action string
	runCapturedChange(t, a, func(ctx context.Context, loop func(func() tea.Cmd), reply toolReplyMsg) error {
		loop(func() tea.Cmd { return a.changeAction("apply") })
		ready, err := captureReady(ctx, a)
		if err != nil {
			return err
		}
		path := filepath.Join(a.Store.Root, "sessions", a.Session.ID+".json.gz")
		if err := os.Rename(path, path+".before"); err != nil {
			return err
		}
		if err := os.Mkdir(path, 0o700); err != nil {
			return err
		}
		loop(func() tea.Cmd {
			a.finishHistory(ready)
			if a.historyWork != ready.operation || a.historyWork.phase != nil || a.historyWork.file.authorized {
				err = errors.New("reference failure did not retain the unstarted reservation")
			} else {
				action = a.historyWork.file.identity.action
			}
			return nil
		})
		if err != nil {
			return err
		}
		if _, err := os.Stat(filepath.Join(a.Directory, "notes.txt")); !errors.Is(err, os.ErrNotExist) {
			return errors.New("file written before its writer reference was saved")
		}
		if err := os.Remove(path); err != nil {
			return err
		}
		if err := os.Rename(path+".before", path); err != nil {
			return err
		}
		loop(a.retryCapturedChange)
		for range 2 {
			ready, err = captureReady(ctx, a)
			if err != nil {
				return err
			}
			loop(func() tea.Cmd { return a.finishHistory(ready) })
		}
		return sent(ctx, seen, "wrote notes.txt")
	})

	history, err := a.Store.FileHistory(a.Session.ID)
	saved, saveErr := a.Store.Load(a.Session.ID)
	if err != nil || saveErr != nil || len(history.Records) != 1 || history.Records[0].Action != action || history.Records[0].Status != "settled" || saved.FileHistory != a.Session.ID {
		t.Fatalf("reference retry lost original reservation: %+v %v/%v", history, err, saveErr)
	}
}
