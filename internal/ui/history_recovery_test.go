package ui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/editor"
	"github.com/erdajt/wraith/internal/runner"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/variables"
	"golang.org/x/sys/unix"
)

func historyRecoveryFixture(t *testing.T, output ...string) (*App, session.FileHistory) {
	t.Helper()
	a := fixture(t)
	a.Directory = t.TempDir()
	a.Config.Terminal.Directory = a.Directory
	a.Session.Directory, a.Session.FileHistory = a.Directory, a.Session.ID
	a.reading, a.loading = true, true
	for _, name := range []string{"a", "b", "c"} {
		if err := os.WriteFile(filepath.Join(a.Directory, name), []byte("private preimage sentinel"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	command := runner.Record{ID: session.ID(), Session: a.Session.ID, Generation: session.ID(), Directory: a.Directory, Shell: "/bin/sh", Environment: os.Environ(), Command: "printf changed > a; printf changed > b; printf changed > c"}
	if len(output) > 0 {
		command.Command += "; printf '%s' " + editor.Quote(output[0])
		command.Agent, command.ShareOutput, command.Notify = true, true, true
	}
	history := session.FileHistory{Version: 1, Root: a.Session.ID, Low: 1, Next: 1}
	history, _, err := prepareCapturedCommand(t.Context(), history, command, 1, 16<<20, 128)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Store.SaveFileHistory(history); err != nil {
		t.Fatal(err)
	}
	finished, err := a.history().Run(t.Context(), command, nil)
	if err != nil || finished.ExitCode != 0 || finished.Finished.IsZero() {
		t.Fatalf("actual captured command: %v", err)
	}
	image, err := pinnedFileImage(history.Records[0].Path)
	if err != nil {
		t.Fatal(err)
	}
	state := image.State
	history.Records[0].Status, history.Records[0].After = "settled", &state
	prior := history.Records[2].Before.State
	history.Records[2].Status, history.Records[2].After = "uncertain", &prior
	if err := a.Store.SaveFileHistory(history); err != nil {
		t.Fatal(err)
	}
	if err := a.Store.Save(a.Session); err != nil {
		t.Fatal(err)
	}
	return a, history
}

func TestHistoryRecoveryInspectsThenAdoptsOnlyUnresolvedPeers(t *testing.T) {
	a, initial := historyRecoveryFixture(t)
	path := initial.Records[2].Path
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := unix.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}
	before, err := pinnedFileImage(initial.Records[1].Path)
	if err != nil {
		t.Fatal(err)
	}
	seen := modelCalls(a, func(string) string { return "unexpected" })
	runWorkspace(t, a, a.openHistoryRecovery(), func(ctx context.Context, loop func(func() tea.Cmd)) error {
		ready, err := captureReady(ctx, a, loop)
		if err != nil {
			return err
		}
		saved, err := a.Store.FileHistory(initial.Root)
		if err != nil || !reflect.DeepEqual(saved, initial) {
			return errors.New("inspection adopted interrupted work without a decision")
		}
		var problem error
		loop(func() tea.Cmd {
			result := <-ready.phase.result
			if result.history != nil || strings.Contains(fmt.Sprintf("%+v", result.recovery), "private preimage sentinel") {
				problem = errors.New("inspection retained private history bytes")
			}
			ready.phase.result <- result
			a.finishHistory(ready)
			a.finishHistory(ready)
			if a.historyWork != nil || a.popup == nil || len(a.popup.Items) != 1 || len(a.recovery.inspection.actions) != 1 || a.recovery.inspection.actions[0].left != 2 {
				problem = errors.New("inspection lost the complete interrupted action")
				return nil
			}
			a.menuKey(tea.KeyMsg{Type: tea.KeyEnter})
			if a.popup == nil || a.popup.Kind != "capture-adoption" {
				problem = errors.New("native recovery menu skipped adoption confirmation")
				return nil
			}
			confirmation := a.popup
			a.busy = true
			a.menuKey(tea.KeyMsg{Type: tea.KeyEnter})
			a.busy = false
			if a.popup != confirmation || a.historyWork != nil {
				problem = errors.New("refused adoption lost its still-valid confirmation")
				return nil
			}
			return a.menuKey(tea.KeyMsg{Type: tea.KeyEnter})
		})
		if problem != nil {
			return problem
		}
		ready, err = captureReady(ctx, a, loop)
		if err == nil {
			loop(func() tea.Cmd { return a.finishHistory(ready) })
		}
		return err
	})
	saved, err := a.Store.FileHistory(initial.Root)
	after, readErr := pinnedFileImage(initial.Records[1].Path)
	if err != nil || readErr != nil || !reflect.DeepEqual(saved.Records[0], initial.Records[0]) || saved.Records[1].Status != "invalidated" || *saved.Records[1].After != before.State || after.State != before.State || !reflect.DeepEqual(saved.Records[2], initial.Records[2]) {
		t.Fatalf("adoption changed terminal peers, files, or uncertain prior observation: %v/%v", err, readErr)
	}
	if a.historyWork != nil || len(a.recovery.inspection.actions) != 1 || a.recovery.inspection.actions[0].left != 1 || len(seen) != 0 || len(a.Session.Messages) != 0 || len(a.pendingRuns) != 0 {
		t.Fatal("partial adoption claimed completion or delivered command evidence")
	}
	if a.popup == nil || a.popup.About != "some files could not be inspected · their changes remain unresolved" {
		t.Fatal("failed file observation did not explain the remaining uncertainty")
	}
}

func TestHistoryRecoveryPreservesMenuAndSessionOwnership(t *testing.T) {
	for _, phase := range []string{"inspection", "adoption"} {
		for _, replacement := range []string{"esc", "other popup", "same session resume"} {
			t.Run(phase+"/"+replacement, func(t *testing.T) {
				a, initial := historyRecoveryFixture(t)
				var expected *menu
				runWorkspace(t, a, a.openHistoryRecovery(), func(ctx context.Context, loop func(func() tea.Cmd)) error {
					ready, err := captureReady(ctx, a, loop)
					if err != nil {
						return err
					}
					if phase == "adoption" {
						loop(func() tea.Cmd {
							a.finishHistory(ready)
							a.menuKey(tea.KeyMsg{Type: tea.KeyEnter})
							return a.menuKey(tea.KeyMsg{Type: tea.KeyEnter})
						})
						ready, err = captureReady(ctx, a, loop)
						if err != nil {
							return err
						}
					}
					loop(func() tea.Cmd {
						switch replacement {
						case "esc":
							a.menuKey(tea.KeyMsg{Type: tea.KeyEsc})
						case "other popup":
							a.popup = &menu{Kind: "models", Title: "another choice"}
						case "same session resume":
							a.resume(initial.Root)
						}
						expected = a.popup
						a.notice = "newer notice"
						return a.finishHistory(ready)
					})
					return nil
				})
				if a.popup != expected || a.notice != "newer notice" || len(a.Session.Messages) != 0 {
					t.Fatal("late recovery reopened or replaced newer UI")
				}
				if operation := a.historyWork; replacement == "same session resume" {
					if operation == nil || operation.readiness == nil || operation.recovery != nil {
						t.Fatal("replacement did not acquire its own evidence inspection")
					}
				} else if operation != nil {
					t.Fatal("dismissed recovery retained its operation")
				}
				if replacement == "same session resume" && a.recovery != nil {
					t.Fatal("same-ID replacement accepted old recovery metadata")
				}
				if replacement != "same session resume" && (a.recovery == nil || a.recovery.failed || phase == "adoption" && len(a.recovery.inspection.actions) != 0) {
					t.Fatal("dismissed menu prevented current recovery metadata from settling")
				}
			})
		}
	}
}

func TestHistoryRecoveryMissingAuthorityDoesNotInitialize(t *testing.T) {
	for _, required := range []bool{false, true} {
		t.Run(fmt.Sprint(required), func(t *testing.T) {
			a := fixture(t)
			a.reading, a.loading = true, true
			if required {
				a.Session.FileHistory = a.Session.ID
			}
			runWorkspace(t, a, a.openHistoryRecovery(), func(ctx context.Context, loop func(func() tea.Cmd)) error {
				ready, err := captureReady(ctx, a, loop)
				if err == nil {
					loop(func() tea.Cmd { return a.finishHistory(ready) })
				}
				return err
			})
			if _, err := a.Store.FileHistory(a.Session.ID); !errors.Is(err, os.ErrNotExist) || a.historyWork != nil || a.recovery.failed != required {
				t.Fatalf("inspection initialized or ignored missing authority: %v", err)
			}
		})
	}
}

func TestCaptureAdoptionRejectsChangedLaterPeerBeforeSaving(t *testing.T) {
	a, history := historyRecoveryFixture(t)
	identity := captureIdentity{root: history.Root, writer: history.Root, generation: history.Records[0].Generation, action: history.Records[0].Action, first: 1, count: 3}
	adoption, err := observeCaptureAdoption(t.Context(), history, identity)
	if err != nil {
		t.Fatal(err)
	}
	history.Records[2].Status, history.Records[2].After = "cancelled", nil
	if err := a.Store.SaveFileHistory(history); err != nil {
		t.Fatal(err)
	}
	if err := saveCaptureAdoption(a.Store, &history, *adoption); err == nil {
		t.Fatal("adoption overwrote a different later-peer outcome")
	}
	saved, err := a.Store.FileHistory(history.Root)
	if err != nil || !reflect.DeepEqual(saved, history) || history.Records[1].Status != "pending" {
		t.Fatalf("conflicting adoption partially mutated the complete action: %v", err)
	}
}

func TestHistoryRecoveryDropsStaleUnobservedDecision(t *testing.T) {
	for _, replacement := range []string{"before failure publication", "after failure publication"} {
		t.Run(replacement, func(t *testing.T) {
			a, initial := historyRecoveryFixture(t)
			path := filepath.Join(a.Store.Root, "file-history", initial.Root+".json.gz")
			runWorkspace(t, a, a.openHistoryRecovery(), func(ctx context.Context, loop func(func() tea.Cmd)) error {
				ready, err := captureReady(ctx, a, loop)
				if err != nil {
					return err
				}
				loop(func() tea.Cmd {
					a.finishHistory(ready)
					return a.menuKey(tea.KeyMsg{Type: tea.KeyEnter})
				})
				if err := os.Rename(path, path+".held"); err != nil {
					return err
				}
				loop(func() tea.Cmd { return a.menuKey(tea.KeyMsg{Type: tea.KeyEnter}) })
				ready, err = captureReady(ctx, a, loop)
				if err != nil {
					return err
				}
				if err := os.Rename(path+".held", path); err != nil {
					return err
				}
				loop(func() tea.Cmd {
					if replacement == "after failure publication" {
						a.finishHistory(ready)
					}
					a.resume(initial.Root)
					a.finishHistory(ready)
					a.retryHistoryRecovery()
					if a.historyWork != nil && a.historyWork.readiness == nil {
						err = errors.New("stale unobserved decision stranded the global history slot")
						return nil
					}
					return a.advanceHistory()
				})
				if err != nil {
					return err
				}
				ready, err = captureReady(ctx, a, loop)
				if err != nil {
					return err
				}
				loop(func() tea.Cmd {
					a.finishHistory(ready)
					return a.runCommand("file-recovery")
				})
				ready, err = captureReady(ctx, a, loop)
				if err == nil {
					loop(func() tea.Cmd { return a.finishHistory(ready) })
				}
				return err
			})
			saved, err := a.Store.FileHistory(initial.Root)
			if err != nil || !reflect.DeepEqual(saved, initial) || a.recovery == nil || a.recovery.failed || len(a.recovery.inspection.actions) != 1 {
				t.Fatalf("replacement observed old decision or lost fresh inspection: %v", err)
			}
		})
	}
}

func TestHistoryRecoveryRedactsWholePathBeforeClipping(t *testing.T) {
	_, history := historyRecoveryFixture(t)
	secret := strings.Repeat("private", 25)
	values := variables.NewSnapshot([]variables.Entry{{Name: "TOKEN", Value: secret}}, nil)
	history.Records[1].Path = "/" + secret + "/" + strings.Repeat("界", 120)
	result, err := inspectRecovery(history, values)
	if err != nil || len(result.actions) != 1 {
		t.Fatalf("bounded inspection: %v", err)
	}
	label := result.actions[0].label
	if utf8.RuneCountInString(label) != 96 || !strings.HasSuffix(label, "…") || strings.Contains(label, "private") || !strings.HasPrefix(label, values.Redact("/"+secret+"/")) || result.actions[0].identity.count != 3 || result.actions[0].identity.action != history.Records[0].Action {
		t.Fatal("inspection clipped before redaction or lost complete action identity")
	}
}
