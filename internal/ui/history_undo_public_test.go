package ui

import (
	"context"
	"errors"
	"os"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestPublicUndoHandsFailedOutcomeToRecoveryWithoutReplay(t *testing.T) {
	for _, navigation := range []string{"inspect", "escape", "resume"} {
		t.Run(navigation, func(t *testing.T) {
			a, initial := historyUndoFixture(t)
			seen := modelCalls(a, func(string) string { return "unexpected" })
			path := initial.Records[2].Path
			runWorkspace(t, a, a.runCommand("undo"), func(ctx context.Context, loop func(func() tea.Cmd)) error {
				for step := range 3 {
					ready, err := captureReady(ctx, a, loop)
					if err != nil {
						return err
					}
					if step == 1 {
						if err := os.WriteFile(path, []byte("external edit"), 0o640); err != nil {
							return err
						}
					}
					loop(func() tea.Cmd { _, cmd := a.Update(ready); return cmd })
				}
				before, err := pinnedFileImage(path)
				if err != nil {
					return err
				}
				var operation *historyOperation
				var problem error
				loop(func() tea.Cmd {
					operation = a.historyWork
					if operation == nil || operation.phase != nil || operation.undo.warning == nil {
						problem = errors.New("did not retain the actual failed undo")
						return nil
					}
					cmd := a.runCommand("file-recovery")
					if a.historyWork != operation || operation.phase == nil || operation.phase.kind != "recover" || a.popup != operation.undo.recovery.menu {
						problem = errors.New("live recovery replaced the original undo operation")
					}
					return cmd
				})
				if problem != nil {
					return problem
				}
				ready, err := captureReady(ctx, a, loop)
				if err != nil {
					return err
				}
				loop(func() tea.Cmd {
					switch navigation {
					case "escape":
						a.menuKey(tea.KeyMsg{Type: tea.KeyEsc})
					case "resume":
						a.resume(initial.Root)
					}
					previous := a.popup
					_, cmd := a.Update(ready)
					a.Update(ready)
					if a.historyWork != nil {
						problem = errors.New("successful inspection did not retire the exact undo")
					} else if navigation == "inspect" {
						if a.popup == nil || a.popup.Kind != "history-recovery" || a.popup.Recovery.inspection.restore == nil || a.popup.Recovery.inspection.restore.sequence != 5 {
							problem = errors.New("native recovery lost the interrupted physical outcome")
						} else if a.popup.Recovery.inspection.restore.writer != operation.undo.request.writer || a.popup.Recovery.inspection.restore.generation != operation.undo.request.generation {
							problem = errors.New("recovery descriptor replaced physical provenance with UI ownership")
						}
					} else if a.popup != previous {
						problem = errors.New("stale recovery reopened its menu")
					}
					return cmd
				})
				if problem != nil {
					return problem
				}
				after, err := pinnedFileImage(path)
				history, loadErr := a.Store.FileHistory(initial.Root)
				if err != nil || loadErr != nil || before.State != after.State || history.Restore == nil || len(history.Records) != 5 || history.Records[3].Status != "settled" || history.Records[4].Status != "pending" || len(seen) != 0 {
					return errors.New("recovery inspection replayed or lost an original outcome")
				}
				return nil
			})
		})
	}
}
