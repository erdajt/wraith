package ui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/session"
)

func TestPromptAdmissionSavesCurrentInputAndOrderedCheckpoints(t *testing.T) {
	a := fixture(t)
	seen := modelCalls(a, func(string) string { return "done" })
	root := a.Session.ID
	if err := a.Store.SaveFileHistory(session.FileHistory{Version: 1, Root: root, Low: 1, Next: 1}); err != nil {
		t.Fatal(err)
	}
	a.Prompt.Set("first accepted")
	result := a.submit()()
	if a.busy || len(a.Session.Messages) != 0 || a.historyWork == nil {
		t.Fatal("preparation admitted words or occupied the model")
	}
	a.Update(tea.WindowSizeMsg{Width: 90, Height: 28})
	a.runCommand("pin keep this current context")
	a.key(key("second accepted"))
	a.submit()
	a.key(key("newer unsent draft 🐈"))
	a.Update(result)
	a.Update(result)
	drain(t, a)

	saved, err := a.Store.Load(root)
	if err != nil || saved.FileHistory != root || len(saved.Messages) != 3 || saved.Draft != "newer unsent draft 🐈" || !slices.Equal(saved.Pins, []string{"keep this current context"}) {
		t.Fatalf("admission overwrote current state: %+v, %v", saved, err)
	}
	for i, text := range []string{"first accepted", "second accepted"} {
		m := saved.Messages[i]
		if m.Content != text || m.Checkpoint == nil || m.Checkpoint.Root != root || m.Checkpoint.Boundary != 1 || m.Checkpoint.Unavailable != "" {
			t.Fatalf("incorrect ordered checkpoint: %+v", m)
		}
	}
	if saved.Messages[0].Checkpoint.ID == saved.Messages[1].Checkpoint.ID {
		t.Fatal("distinct prompts shared checkpoint identity")
	}
	if len(seen) != 1 {
		t.Fatalf("provider received %d calls instead of one", len(seen))
	}
	request := <-seen
	if !strings.Contains(request, saved.Pins[0]) || strings.Index(request, "first accepted") >= strings.Index(request, "second accepted") || strings.Contains(request, saved.Draft) || strings.Contains(request, saved.Messages[0].Checkpoint.ID) || len(seen) != 0 {
		t.Fatalf("provider request lost order/privacy or was duplicated: %q", request)
	}
}

func TestPromptPreparationKeepsRealPermissionMenus(t *testing.T) {
	for kind, arguments := range map[string]string{
		"read": `{"path":"notes.txt"}`, "write": `{"path":"new.txt","content":"forbidden"}`,
		"request_command": requesting("printf forbidden > notes.txt", ""),
	} {
		t.Run(kind, func(t *testing.T) {
			a := filing(t, "manual")
			seen := modelCalls(a, func(string) string { return "noted" })
			keep(t, a, "notes.txt", "the plan")
			first := requestsTool(a, kind, arguments)
			runWorkspace(t, a, first, func(ctx context.Context, loop func(func() tea.Cmd)) error {
				if err := settled(ctx, loop, func() bool { return a.popup != nil || a.held != nil }); err != nil {
					return err
				}
				var menu *menu
				var generation string
				var restore func()
				var failure error
				loop(func() tea.Cmd {
					a.openHeld(true)
					menu, generation = a.popup, a.generation
					if a.asking() == nil {
						failure = errors.New("missing permission menu")
						return nil
					}
					if failure = a.Store.Save(a.Session); failure != nil {
						return nil
					}
					restore = blockDraftSave(t, a, a.Session.ID)
					a.Prompt.Set("replace old request")
					return a.submit()
				})
				if failure != nil {
					return failure
				}
				if err := settled(ctx, loop, func() bool { return a.admission != nil && a.admission.failed }); err != nil {
					return err
				}
				loop(func() tea.Cmd {
					menu.Index = 0
					a.menuKey(tea.KeyMsg{Type: tea.KeyEnter})
					if a.popup != menu || a.generation != generation || len(seen) != 0 {
						failure = errors.New("held permission ran, disappeared or changed owner")
					}
					data, err := os.ReadFile(filepath.Join(a.Directory, "notes.txt"))
					_, made := os.Stat(filepath.Join(a.Directory, "new.txt"))
					if err != nil || string(data) != "the plan" || !os.IsNotExist(made) || len(a.jobs.Snapshot()) != 0 {
						failure = errors.New("held permission produced an effect")
					}
					a.Update(tick(time.Now()))
					if a.historyWork != nil || !a.admission.failed {
						failure = errors.New("failure retried without a user action")
					}
					restore()
					return a.runCommand("retry")
				})
				if failure != nil {
					return failure
				}
				if err := settled(ctx, loop, func() bool { return a.admission == nil && !a.busy }); err != nil {
					return err
				}
				loop(func() tea.Cmd {
					if a.popup == menu || a.made() != nil || a.generation == generation {
						failure = errors.New("successful replacement retained the superseded request")
					}
					if len(seen) != 1 {
						failure = errors.New("replacement did not reach the provider exactly once")
					} else if !strings.Contains(<-seen, "replace old request") {
						failure = errors.New("provider did not receive the replacement")
					}
					data, err := os.ReadFile(filepath.Join(a.Directory, "notes.txt"))
					_, made := os.Stat(filepath.Join(a.Directory, "new.txt"))
					if err != nil || string(data) != "the plan" || !os.IsNotExist(made) || len(a.jobs.Snapshot()) != 0 {
						failure = errors.New("superseded permission produced an effect")
					}
					return nil
				})
				return failure
			})
		})
	}
}

func TestPromptReadFailureRetriesOnlyExplicitlyAndCancelIgnoresLateResult(t *testing.T) {
	a := fixture(t)
	seen := modelCalls(a, func(string) string { return "done" })
	path := filepath.Join(a.Store.Root, "file-history", a.Session.ID+".json.gz")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("corrupt"), 0600); err != nil {
		t.Fatal(err)
	}
	a.Prompt.Set("  accepted once\n")
	a.Update(a.submit()())
	if a.admission == nil || !a.admission.failed || len(a.Session.Messages) != 0 || len(a.queued) != 1 {
		t.Fatal("corrupt history admitted or lost accepted words")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	a.Update(tick(time.Now()))
	if a.historyWork != nil || len(seen) != 0 {
		t.Fatal("failure retried on tick")
	}
	a.runCommand("retry")
	result := a.listen()()
	read := a.historyWork
	a.runCommand("cancel")
	if a.admission != nil || a.historyWork != read || a.Prompt.String() != "  accepted once\n" {
		t.Fatal("cancel lost input or released the active reader early")
	}
	a.Update(result)
	a.Update(result)
	if a.historyWork != nil || len(a.Session.Messages) != 0 || len(seen) != 0 {
		t.Fatal("cancelled result published or restarted work")
	}
}
