package ui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/editor"
	"github.com/erdajt/wraith/internal/session"
)

// promptRestoreFixture has a conversation whose second prompt changed the files a and b.
func promptRestoreFixture(t *testing.T) *App {
	t.Helper()
	a, _ := historyUndoFixture(t)
	a.loading = false
	a.Session.Title = "parser work"
	a.Session.Messages = []session.Message{
		{Role: "user", Content: "earlier prompt"}, {Role: "assistant", Content: "noted"},
		{Role: "user", Content: "change the files", Checkpoint: &session.FileCheckpoint{ID: session.ID(), Root: a.Session.ID, Boundary: 2}},
		{Role: "assistant", Content: "changed"},
	}
	if err := a.Store.Save(a.Session); err != nil {
		t.Fatal(err)
	}
	return a
}

// drawnMenu is the open menu as the user reads it, on one line and without tips.
func drawnMenu(a *App) string {
	if a.popup == nil {
		return ""
	}
	a.width, a.height, a.Config.Tips = 80, 24, false
	return strings.Join(strings.Fields(strings.ReplaceAll(ansi.Strip(strings.Join(a.menuFrame(), " ")), "│", " ")), " ")
}

// chooseFork picks one of the edit choices, reporting whether it was offered.
func chooseFork(a *App, value string) bool {
	if a.popup == nil || a.popup.Kind != "fork" {
		return false
	}
	a.popup.Index = slices.IndexFunc(a.popup.Items, func(choice item) bool { return choice.Value == value })
	if a.popup.Index < 0 {
		return false
	}
	a.key(tea.KeyMsg{Type: tea.KeyEnter})
	return true
}

func TestPromptEditRestoresTheFilesOfItsTurn(t *testing.T) {
	a, _ := changing(t, "manual")
	a.reading = true
	a.Config.Titles = false
	a.Session.Directory = a.Directory
	a.Client = a.providerClient(a.Config)
	path, made := filepath.Join(a.Directory, "notes.txt"), filepath.Join(a.Directory, "made.txt")
	if err := os.WriteFile(path, []byte("original\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	var requests atomic.Int32
	seen := modelCalls(a, func(string) string {
		switch requests.Add(1) {
		case 1:
			return "```wraith-tool\n{\"tool\":\"extension\",\"name\":\"put\",\"arguments\":{\"path\":\"notes.txt\",\"content\":\"first\\n\"}}\n```"
		case 3:
			return "```wraith-run\n{\"command\":\"printf 'second\\n' >> notes.txt; printf 'created\\n' > made.txt\",\"reason\":\"finish the files\"}\n```"
		default:
			return "done"
		}
	})
	idle := func(calls int32) func() bool {
		return func() bool {
			return requests.Load() == calls && !a.busy && a.made() == nil && a.admission == nil && a.historyWork == nil && len(a.capturedJobs) == 0 && len(a.jobs.Snapshot()) == 0
		}
	}
	a.Prompt.Set("write the notes")
	a.submit()
	admitted(t, a, a.conversation)
	a.reading = false

	runWorkspace(t, a, a.next(), func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := offeredChange(ctx, loop, a); err != nil {
			return err
		}
		loop(func() tea.Cmd { return a.changeAction("apply") })
		if err := settled(ctx, loop, idle(2)); err != nil {
			return err
		}
		loop(func() tea.Cmd { a.Prompt.Set("extend the notes"); return a.submit() })
		if err := settled(ctx, loop, func() bool { return a.popup != nil && a.popup.Kind == "approval" }); err != nil {
			return err
		}
		loop(func() tea.Cmd { return a.runApproved() })
		if err := settled(ctx, loop, idle(4)); err != nil {
			return err
		}
		if data, err := os.ReadFile(path); err != nil || string(data) != "first\nsecond\n" {
			return fmt.Errorf("the second turn did not change the file: %q %v", data, err)
		}

		original := a.Session.ID
		var problem error
		loop(func() tea.Cmd {
			index := slices.IndexFunc(a.Session.Messages, func(m session.Message) bool { return m.Content == "extend the notes" })
			a.Prompt.Set("unsent words")
			a.runAction("message.edit", workspaceMessageID(a.Session, index))
			if !chooseFork(a, "restore") || a.popup == nil || a.popup.Kind != "fork-draft-preview" || a.historyWork != nil {
				problem = errors.New("restoring skipped the draft question: " + a.notice)
				return nil
			}
			a.key(key(":"))
			a.key(key("q"))
			a.key(tea.KeyMsg{Type: tea.KeyEnter})
			a.popup.Index = len(a.popup.Items) - 1
			return a.key(tea.KeyMsg{Type: tea.KeyEnter})
		})
		if problem != nil {
			return problem
		}
		if err := settled(ctx, loop, idle(4)); err != nil {
			return err
		}

		image, err := pinnedFileImage(path)
		_, madeErr := os.Stat(made)
		if err != nil || string(image.Data) != "first\n" || image.State.Mode != 0o640 || !errors.Is(madeErr, os.ErrNotExist) {
			return fmt.Errorf("files did not return to the prompt: %q %v/%v", image.Data, err, madeErr)
		}
		loop(func() tea.Cmd {
			saved, err := a.Store.Load(original)
			last := session.Message{}
			if err == nil {
				last = saved.Messages[len(saved.Messages)-1]
			}
			switch {
			case err != nil || saved.Draft != "unsent words" || !strings.Contains(last.Content, "the user put files back to an earlier state"):
				problem = fmt.Errorf("the original lost its draft or the outcome: %+v %v", last, err)
			case a.Session.ID == original || a.Prompt.String() != "extend the notes" || !strings.HasPrefix(a.notice, "files restored: ") || !strings.Contains(a.notice, "fork opened"):
				problem = fmt.Errorf("the edited prompt did not open: %q %q", a.Prompt.String(), a.notice)
			}
			a.confirmFork(0)
			if problem == nil && (chooseFork(a, "restore") || !strings.Contains(drawnMenu(a), "copied from another conversation")) {
				problem = errors.New("a copied prompt offered files of another conversation")
			}
			a.popup = nil
			a.Prompt.Set("extend them differently")
			return a.submit()
		})
		if problem != nil {
			return problem
		}
		return settled(ctx, loop, idle(5))
	})

	last := ""
	for range 5 {
		last = <-seen
	}
	if !strings.Contains(last, "extend them differently") || !strings.Contains(last, "write the notes") || strings.Contains(last, "extend the notes") || strings.Contains(last, "earlier state") {
		t.Fatalf("the branch sent the wrong history: %q", last)
	}
}

func TestPromptRestoreIsRefusedInPlainWords(t *testing.T) {
	for scenario, reason := range map[string]string{
		"no record": "no file record", "older": "no file record", "running": "still running when this prompt was sent", "recovery": "file recovery was unfinished", "changed file": "cannot safely put back: b", "unfinished restoration": "settle it with /file-recovery",
	} {
		t.Run(scenario, func(t *testing.T) {
			a := promptRestoreFixture(t)
			original, checkpoint := a.Session.ID, a.Session.Messages[2].Checkpoint
			switch scenario {
			case "no record":
				a.Session.Messages[2].Checkpoint = nil
			case "older":
				checkpoint.Unavailable = "capture-unavailable"
			case "running":
				checkpoint.Unavailable = "file-writers-active"
			case "recovery":
				checkpoint.Unavailable = "file-recovery-required"
			case "changed file":
				if err := os.WriteFile(filepath.Join(a.Directory, "b"), []byte("external"), 0o640); err != nil {
					t.Fatal(err)
				}
			case "unfinished restoration":
				interruptedRestore(t, a)
			}
			before, err := a.Store.FileHistory(original)
			if err != nil {
				t.Fatal(err)
			}

			a.confirmFork(2)
			if scenario == "changed file" || scenario == "unfinished restoration" {
				if !chooseFork(a, "restore") {
					t.Fatalf("restoring was not offered: %s", a.notice)
				}
				pump(t, a, "the refusal", func() bool { return a.historyWork == nil })
			}
			if drawn := drawnMenu(a); !strings.Contains(drawn, reason) || strings.Contains(drawn, "restore files") {
				t.Fatalf("the choices did not give the reason: %q %q", drawn, a.notice)
			}
			after, err := a.Store.FileHistory(original)
			if err != nil || after.Next != before.Next {
				t.Fatalf("a refusal changed the history: %v", err)
			}

			if !chooseFork(a, "draft") || a.Session.ID == original || a.Prompt.String() != "change the files" {
				t.Fatalf("the prompt cannot be edited while keeping files: %s", a.notice)
			}
		})
	}
}

// TestPromptRestoreOpensTheBranchUnlessSomethingIsNewer keeps restored files whatever the user does meanwhile.
func TestPromptRestoreOpensTheBranchUnlessSomethingIsNewer(t *testing.T) {
	for _, scenario := range []string{"editor", "package list", "closing list", "shell", "other pane", "command", "waiting editor", "draft", "prompt", "open editor", "command line", "menu", "failed save", "other conversation"} {
		t.Run(scenario, func(t *testing.T) {
			a := promptRestoreFixture(t)
			loadPlugins(t, a, "")
			a.Config.Editor = []string{"true"}
			pane := surfaceFixture(t, a, false).ID
			if strings.HasSuffix(scenario, "list") {
				surfaceWindowFixture(t, a, pane, true)
			}
			if scenario == "shell" {
				storeShell(t, a, "scratch")
			}
			original := a.Session.ID
			other := session.New(a.Session.Model)
			other.Directory = a.Directory
			if err := a.Store.Save(other); err != nil {
				t.Fatal(err)
			}
			seen := modelCalls(a, func(string) string { return "answered" })

			a.confirmFork(2)
			if !chooseFork(a, "restore-editor") {
				t.Fatalf("restoring was not offered: %s", a.notice)
			}
			interrupted, ran, opened := false, false, (*editor.File)(nil)
			deadline := time.After(5 * time.Second)
			for a.historyWork != nil && a.historyWork.undo != nil {
				var message tea.Msg
				select {
				case message = <-a.events:
				case <-deadline:
					t.Fatal("the restore did not finish")
				}
				if ready, ok := message.(historyReadyMsg); ok && ready.phase.kind == "apply" && !interrupted {
					interrupted = true
					switch scenario {
					case "draft":
						a.Prompt.Set("newer words")
					case "prompt":
						a.Prompt.Set("newer prompt")
						a.submit()
					case "closing list":
						a.runAction("window.close", "")
						if a.focusedSurfaceView() != nil {
							t.Fatal("the list did not close")
						}
					case "other pane":
						surfaceWindowFixture(t, a, pane, true)
					case "command":
						a.raise(&question{label: "command", open: func() tea.Cmd { return nil }})
					case "waiting editor":
						a.afterTurn("editor", "the editor", func() tea.Cmd { ran = true; return nil })
					case "open editor":
						a.edit("draft", "", "", -1)
						if opened = a.editorFile; opened == nil {
							t.Fatalf("the user's own editor did not open: %s", a.notice)
						}
					case "command line":
						a.Prompt.Mode = "normal"
						a.key(key(":"))
						a.key(key("w"))
					case "menu":
						a.popup = &menu{Kind: "leader", Title: "newer menu"}
					case "failed save":
						saved := filepath.Join(a.Store.Root, "sessions", original+".json.gz")
						if err := errors.Join(os.Remove(saved), os.MkdirAll(filepath.Join(saved, "held"), 0o700)); err != nil {
							t.Fatal(err)
						}
					case "other conversation":
						a.resume(other.ID)
					}
				}
				a.Update(message)
			}

			for _, name := range []string{"a", "b"} {
				if data, err := os.ReadFile(filepath.Join(a.Directory, name)); err != nil || string(data) != "original" {
					t.Fatalf("%s was not restored: %q %v", name, data, err)
				}
			}
			switch scenario {
			case "editor", "package list", "closing list":
				if a.Session.ID == original || !a.editing || a.editorFile == nil {
					t.Fatalf("the editor did not open: %s", a.notice)
				}
				a.discardEditor()
				return
			case "other conversation":
				if a.Session.ID != other.ID || a.notice != `files restored in "parser work": a, b` {
					t.Fatalf("the restore took over another conversation: %q", a.notice)
				}
				return
			case "draft":
				if a.Prompt.String() != "newer words" || !strings.Contains(a.notice, "draft changed") {
					t.Fatalf("newer words were replaced: %q %q", a.Prompt.String(), a.notice)
				}
			case "open editor":
				if a.editorFile != opened || !strings.Contains(a.notice, "edit the prompt again") {
					t.Fatalf("the user's own editor was dropped: %q", a.notice)
				}
				a.discardEditor()
			case "failed save":
				if !strings.HasPrefix(a.notice, "files restored: a, b · ") || !strings.HasSuffix(a.notice, "edit the prompt again to open it") {
					t.Fatalf("the save error hid the restored files: %q", a.notice)
				}
			case "command line":
				a.key(tea.KeyMsg{Type: tea.KeyEnter})
				drain(t, a)
				if len(seen) != 0 || a.Prompt.String() != "" {
					t.Fatalf("a half-typed command sent the old prompt: %q", a.notice)
				}
			case "waiting editor":
				if !ran || !strings.Contains(a.notice, "edit the prompt again") {
					t.Fatalf("the waiting editor was dropped: %q", a.notice)
				}
			case "shell", "other pane", "command":
				if (a.held != nil) != (scenario == "command") || (a.focusedSurfaceView() == nil) != (scenario == "command") || !strings.Contains(a.notice, "edit the prompt again") {
					t.Fatalf("newer work lost its place: %q", a.notice)
				}
			case "menu":
				if a.popup == nil || a.popup.Title != "newer menu" || !strings.Contains(a.notice, "edit the prompt again") {
					t.Fatalf("a newer menu was replaced: %q", a.notice)
				}
			case "prompt":
				drain(t, a)
				if len(seen) != 1 || !strings.Contains(<-seen, "newer prompt") {
					t.Fatalf("the newer prompt was lost: %q", a.notice)
				}
			}
			if a.Session.ID != original {
				t.Fatal("a branch opened over newer work")
			}
		})
	}
}

func TestPromptRestoreStopsTheReplyFirst(t *testing.T) {
	a := promptRestoreFixture(t)
	original, stopped := a.Session.ID, false
	a.generation, a.agentStopped = session.ID(), false
	a.busy, a.cancel = true, func() { stopped = true }
	a.partial = session.Message{Role: "assistant", Content: "looking"}

	a.confirmFork(2)
	if !chooseFork(a, "restore") || !stopped || a.historyWork != nil {
		t.Fatalf("the reply was not stopped before the files: %s", a.notice)
	}
	finish(a, "looking", context.Canceled)
	pump(t, a, "the restore after the reply", func() bool { return !a.busy && a.historyWork == nil && a.Session.ID != original })
	saved, err := a.Store.Load(original)
	data, readErr := os.ReadFile(filepath.Join(a.Directory, "a"))
	if err != nil || readErr != nil || string(data) != "original" || !slices.ContainsFunc(saved.Messages, func(m session.Message) bool { return m.Content == "looking" }) {
		t.Fatalf("the restore lost the stopped reply or the files: %q %v/%v", data, err, readErr)
	}
}

// interruptedRestore leaves a restoration with one of its two files back, as a crash would.
func interruptedRestore(t *testing.T, a *App) {
	t.Helper()
	history, err := a.Store.FileHistory(a.Session.ID)
	if err != nil {
		t.Fatal(err)
	}
	request := restoreRequest{selection: restoreSelection{boundary: 2}, writer: a.Session.ID, generation: session.ID(), action: session.ID()}
	history, _, err = prepareRestore(t.Context(), history, request, 16<<20, 128)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Store.SaveFileHistory(history); err != nil {
		t.Fatal(err)
	}
	if progress, err := applyRestore(t.Context(), a.Store, &history); err != nil || progress != nil {
		t.Fatalf("first file of the restore: %v", err)
	}
}

func TestInterruptedPromptRestoreContinuesAfterACrash(t *testing.T) {
	a := promptRestoreFixture(t)
	interruptedRestore(t, a)
	first, err := pinnedFileImage(filepath.Join(a.Directory, "a"))
	if err != nil {
		t.Fatal(err)
	}
	saved, err := a.Store.Load(a.Session.ID)
	if err != nil {
		t.Fatal(err)
	}
	a.Close()
	t.Chdir(a.Directory)
	a, err = New(a.Config, a.Paths, saved, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.Close)
	seen := modelCalls(a, func(string) string { return "answered" })

	a.Prompt.Set("after the crash")
	a.submit()
	admitted(t, a, a.conversation)
	if !strings.Contains(a.notice, "restoration is unfinished · settle it with /file-recovery") {
		t.Fatalf("nothing pointed to the unfinished restore: %q", a.notice)
	}
	drain(t, a)

	a.runCommand("file-recovery")
	pump(t, a, "recovery inspection", func() bool { return a.historyWork == nil })
	if a.popup == nil {
		t.Fatalf("recovery offered nothing: %s", a.notice)
	}
	a.popup.Index = slices.IndexFunc(a.popup.Items, func(choice item) bool { return choice.Value == "restore-retry" })
	a.key(tea.KeyMsg{Type: tea.KeyEnter})
	pump(t, a, "the rest of the restore", func() bool { return a.historyWork == nil })

	a.confirmFork(2)
	if !chooseFork(a, "restore") {
		t.Fatalf("the prompt could not be edited after recovery: %s", a.notice)
	}
	pump(t, a, "the repeated edit", func() bool { return a.historyWork == nil })
	again, err := pinnedFileImage(filepath.Join(a.Directory, "a"))
	second, readErr := os.ReadFile(filepath.Join(a.Directory, "b"))
	if err != nil || readErr != nil || again.State != first.State || string(second) != "original" {
		t.Fatalf("the repeated edit rewrote a restored file or missed one: %q %v/%v", second, err, readErr)
	}
	if a.Session.ID == saved.ID || a.Prompt.String() != "change the files" || len(seen) != 1 {
		t.Fatalf("the edited prompt did not open: %q", a.notice)
	}
}
