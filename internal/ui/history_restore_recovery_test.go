package ui

import (
	"context"
	"errors"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/runner"
	"github.com/erdajt/wraith/internal/session"
)

func restoreRecoveryFixture(t *testing.T) (*App, session.FileHistory) {
	t.Helper()
	a, history := historyUndoFixture(t)
	request := restoreRequest{selection: restoreSelection{writer: a.Session.ID, generation: history.Records[2].Generation}, writer: session.ID(), generation: session.ID(), action: session.ID()}
	history, _, err := prepareRestore(t.Context(), history, request, 16<<20, 128)
	if err != nil || history.Restore == nil {
		t.Fatalf("actual restoration preparation: %v", err)
	}
	if err := a.Store.SaveFileHistory(history); err != nil {
		t.Fatal(err)
	}
	return a, history
}

func TestHistoryRestoreRecoveryNativeDecisions(t *testing.T) {
	for _, scenario := range []string{"retry applying", "adopt ambiguous", "adopt after stopped prefix", "stop ambiguous", "finish settled", "finish after edit", "replace after resolve", "changed writer"} {
		t.Run(scenario, func(t *testing.T) {
			a, initial := restoreRecoveryFixture(t)
			if scenario == "finish settled" || scenario == "finish after edit" {
				for range 2 {
					if progress, err := applyRestore(t.Context(), a.Store, &initial); err != nil || progress != nil {
						t.Fatalf("actual restore effect: %v", err)
					}
				}
			} else {
				initial.Restore.Applying = initial.Restore.First
				if err := a.Store.SaveFileHistory(initial); err != nil {
					t.Fatal(err)
				}
			}
			path := initial.Records[3].Path
			if scenario == "adopt after stopped prefix" {
				decision := restoreResolution{root: initial.Root, action: initial.Restore.Action, sequence: initial.Restore.First, adopt: true}
				if progress, err := resolveRestore(t.Context(), a.Store, &initial, decision); err != nil || progress != nil {
					t.Fatalf("actual earlier adoption: %v", err)
				}
				initial.Restore.Applying = initial.Restore.First + 1
				if err := a.Store.SaveFileHistory(initial); err != nil {
					t.Fatal(err)
				}
				path = initial.Records[4].Path
			}
			if strings.Contains(scenario, "ambiguous") || scenario == "adopt after stopped prefix" || scenario == "finish after edit" {
				if err := os.WriteFile(path, []byte("external after interruption"), 0o640); err != nil {
					t.Fatal(err)
				}
			}
			before, err := pinnedFileImage(path)
			if err != nil {
				t.Fatal(err)
			}
			secondBefore, err := pinnedFileImage(initial.Records[4].Path)
			if err != nil {
				t.Fatal(err)
			}
			seen := modelCalls(a, func(string) string { return "unexpected" })
			var command runner.Record
			if scenario == "finish settled" {
				command, err = a.history().Run(t.Context(), runner.Record{ID: session.ID(), Session: a.Session.ID, Directory: a.Directory, Shell: "/bin/sh", Command: "printf restore-held-result", Agent: true, ShareOutput: true}, nil)
				if err != nil || command.ExitCode != 0 {
					t.Fatalf("actual reportable command: %v", err)
				}
				a.reconcileJobs()
				runWorkspace(t, a, a.advance(), func(ctx context.Context, loop func(func() tea.Cmd)) error {
					ready, err := captureReady(ctx, a, loop)
					if err == nil {
						loop(func() tea.Cmd { return a.finishHistory(ready) })
					}
					return err
				})
				candidate, _, _ := a.undelivered()
				if a.readiness == nil || !a.readiness.known || a.readiness.failed || !a.readiness.available.restore || len(a.readiness.available.commands) != 0 || len(candidate.DeliveredRuns) != 0 {
					t.Fatal("active restoration did not independently hold recovered evidence")
				}
			}
			runWorkspace(t, a, a.openHistoryRecovery(), func(ctx context.Context, loop func(func() tea.Cmd)) error {
				ready, err := captureReady(ctx, a, loop)
				if err != nil {
					return err
				}
				if current, err := pinnedFileImage(path); err != nil || current.State != before.State {
					return errors.New("inspection restarted a file effect")
				}
				loop(func() tea.Cmd { return a.finishHistory(ready) })
				if scenario == "changed writer" {
					changed := initial
					changed.Records = slices.Clone(initial.Records)
					for i := 3; i < len(changed.Records); i++ {
						changed.Records[i].Writer = initial.Root
					}
					if err := a.Store.SaveFileHistory(changed); err != nil {
						return err
					}
				}
				choice := "restore-retry"
				switch scenario {
				case "adopt ambiguous", "adopt after stopped prefix":
					choice = "restore-adopt"
				case "stop ambiguous", "finish after edit":
					choice = "restore-stop"
				case "finish settled":
					choice = "restore-finish"
				}
				loop(func() tea.Cmd {
					if a.popup == nil || a.recovery == nil || a.recovery.inspection.restore.writer == a.Session.ID {
						err = errors.New("inspector lost original restore writer")
						return nil
					}
					index := slices.IndexFunc(a.popup.Items, func(entry item) bool { return entry.Value == choice })
					if scenario == "adopt after stopped prefix" && slices.ContainsFunc(a.popup.Items, func(entry item) bool { return entry.Value == "restore-retry" }) {
						err = errors.New("stopped restoration offered further physical effects")
						return nil
					}
					if index < 0 {
						err = errors.New("native recovery menu omitted the actual decision")
						return nil
					}
					a.popup.Index = index
					if choice == "restore-adopt" {
						a.menuKey(tea.KeyMsg{Type: tea.KeyEnter})
						if a.popup == nil || a.popup.Kind != "restore-adoption" {
							err = errors.New("restore adoption skipped explicit confirmation")
							return nil
						}
					}
					confirmation := a.popup
					a.busy = true
					a.menuKey(tea.KeyMsg{Type: tea.KeyEnter})
					a.busy = false
					if a.popup != confirmation || a.historyWork != nil {
						err = errors.New("busy restore decision lost its confirmation")
						return nil
					}
					return a.menuKey(tea.KeyMsg{Type: tea.KeyEnter})
				})
				if err != nil {
					return err
				}
				for step := 0; step < 5; step++ {
					ready, err = captureReady(ctx, a, loop)
					if err != nil {
						return err
					}
					done := false
					loop(func() tea.Cmd {
						if step == 0 && scenario == "replace after resolve" {
							a.resume(initial.Root)
							a.notice = "replacement notice"
						}
						cmd := a.finishHistory(ready)
						a.finishHistory(ready)
						done = a.historyWork == nil || a.historyWork.phase == nil
						return cmd
					})
					if done {
						return nil
					}
				}
				return errors.New("restore recovery did not settle its bounded effects")
			})
			saved, err := a.Store.FileHistory(initial.Root)
			current, readErr := pinnedFileImage(path)
			if err != nil || readErr != nil || len(seen) != 0 {
				t.Fatalf("restore recovery: %v/%v", err, readErr)
			}
			if scenario != "retry applying" && scenario != "finish settled" {
				second, err := pinnedFileImage(initial.Records[4].Path)
				if err != nil || second.State != secondBefore.State {
					t.Fatalf("recovery changed the unstarted second target: %v", err)
				}
			}
			if scenario == "changed writer" || scenario == "stop ambiguous" {
				if a.historyWork == nil || a.historyWork.phase != nil || saved.Restore == nil || saved.Restore.Applying != initial.Restore.Applying || current.State != before.State || len(a.Session.Messages) != 0 {
					t.Fatal("unsafe or mismatched recovery changed files or claimed completion")
				}
				return
			}
			if a.historyWork != nil || saved.Restore != nil || saved.Records[3].Writer != initial.Records[3].Writer || saved.Records[3].Generation != initial.Records[3].Generation {
				t.Fatal("completed recovery lost fixed original provenance")
			}
			switch scenario {
			case "retry applying", "finish settled":
				if string(current.Data) != "original" || saved.Records[3].Status != "settled" || saved.Records[4].Status != "settled" {
					t.Fatal("explicit verified retry did not restore its original targets")
				}
				if scenario == "finish settled" && current.State != before.State {
					t.Fatal("finishing settled recovery rewrote a file")
				}
				if messages := a.Session.Messages; len(messages) != 1 || messages[0].Content != "the user put files back to an earlier state. files restored: a, b" || scenario == "finish settled" && a.notice != "files restored: a, b" {
					t.Fatalf("the restored files were not reported: %q %+v", a.notice, messages)
				}
				if scenario == "finish settled" {
					a.loading, a.popup = false, nil
					if !a.storeDeliveries() {
						t.Fatal("resolved restoration did not permit evidence persistence")
					}
					conversation, err := a.Store.Load(a.Session.ID)
					if err != nil || !slices.Equal(conversation.DeliveredRuns, []string{command.ID}) {
						t.Fatalf("finished restoration did not release its recovered result: %v", err)
					}
				}
			case "finish after edit":
				if current.State != before.State || saved.Records[3].Status != "settled" || saved.Records[4].Status != "settled" || a.notice != "file restoration finished · restored: b · kept as is: a" {
					t.Fatalf("finishing replaced a later edit or called it restored: %q", a.notice)
				}
			case "adopt ambiguous":
				if current.State != before.State || saved.Records[3].Status != "invalidated" || *saved.Records[3].After != before.State || saved.Records[4].Status != "cancelled" || !strings.Contains(a.notice, "stopped") {
					t.Fatal("adoption repeated an effect or claimed successful restoration")
				}
			case "adopt after stopped prefix":
				if !reflect.DeepEqual(saved.Records[3], initial.Records[3]) || saved.Records[4].Status != "invalidated" || *saved.Records[4].After != before.State {
					t.Fatal("later ambiguous adoption lost its stopped prefix or observed state")
				}
			case "replace after resolve":
				if current.State != before.State || saved.Records[3].Status != "cancelled" || saved.Records[4].Status != "cancelled" || a.notice != "file restoration stopped · kept as is: a, b" || len(a.Session.Messages) != 0 {
					t.Fatal("old recovery continued or published after replacement")
				}
			}
		})
	}
}

func TestHistoryRestoreRecoveryDoesNotReobserveAfterReplacement(t *testing.T) {
	a, initial := restoreRecoveryFixture(t)
	initial.Restore.Applying = initial.Restore.First
	if err := a.Store.SaveFileHistory(initial); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(initial.Records[3].Path, []byte("ambiguous external state"), 0o640); err != nil {
		t.Fatal(err)
	}
	runWorkspace(t, a, a.openHistoryRecovery(), func(ctx context.Context, loop func(func() tea.Cmd)) error {
		ready, err := captureReady(ctx, a, loop)
		if err != nil {
			return err
		}
		loop(func() tea.Cmd {
			a.finishHistory(ready)
			return a.menuKey(tea.KeyMsg{Type: tea.KeyEnter})
		})
		ready, err = captureReady(ctx, a, loop)
		if err != nil {
			return err
		}
		loop(func() tea.Cmd {
			a.finishHistory(ready)
			if a.historyWork == nil || a.historyWork.undo.progress != nil || a.historyWork.undo.retry != "resolve" {
				err = errors.New("failed baseline resolution did not retain its decision")
				return nil
			}
			a.resume(initial.Root)
			cmd := a.retryHistoryUndo()
			if a.historyWork.phase.kind != "finish" || !a.historyWork.undo.finish.abandon {
				err = errors.New("stale no-receipt retry authorized another observation")
			}
			return cmd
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
	saved, err := a.Store.FileHistory(initial.Root)
	if err != nil || !reflect.DeepEqual(saved, initial) || a.historyWork != nil || a.notice != "restoration stopped · check /file-recovery" || len(a.Session.Messages) != 0 {
		t.Fatalf("unsafe abandonment replaced ambiguous authority: %q %v", a.notice, err)
	}
}
