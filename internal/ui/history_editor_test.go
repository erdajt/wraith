package ui

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/session"
)

type capturedEditorProgram struct {
	workspaceProgram
	edits chan editedMsg
}

func (p *capturedEditorProgram) Update(message tea.Msg) (tea.Model, tea.Cmd) {
	if edited, ok := message.(editedMsg); ok {
		cmd := p.app.receiveCapturedEdit(edited, 16<<20, 128)
		p.edits <- edited
		return p, cmd
	}
	_, cmd := p.workspaceProgram.Update(message)
	return p, cmd
}

// runCapturedEditor routes actual external-editor callbacks through the inactive durable adapter.
func runCapturedEditor(t *testing.T, a *App, first tea.Cmd, work func(context.Context, func(func() tea.Cmd), <-chan editedMsg) error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	model := &capturedEditorProgram{edits: make(chan editedMsg, 4)}
	model.app, model.first = a, first
	program := tea.NewProgram(model, tea.WithContext(ctx), tea.WithInput(strings.NewReader("")), tea.WithOutput(io.Discard), tea.WithoutRenderer(), tea.WithoutSignalHandler())
	model.work = func() error {
		return work(ctx, func(step func() tea.Cmd) {
			done := make(chan struct{})
			program.Send(onLoop{step, done})
			select {
			case <-done:
			case <-ctx.Done():
			}
		}, model.edits)
	}
	if _, err := program.Run(); err != nil || model.err != nil {
		t.Fatalf("captured editor did not complete: %v %v", err, model.err)
	}
}

func TestCapturedEditorProposalAndHistoricalFile(t *testing.T) {
	for _, kind := range []string{"change", "file"} {
		t.Run(kind, func(t *testing.T) {
			a, seen := changing(t, "manual")
			a.reading, a.agentStopped = true, true
			a.Config.Editor = []string{"sh", "-c", `printf 'edited\n' > "$1"`, "editor"}
			path := filepath.Join(a.Directory, "notes.txt")
			if err := os.WriteFile(path, []byte("original"), 0o640); err != nil {
				t.Fatal(err)
			}
			var first tea.Cmd
			if kind == "change" {
				first = put(a, "notes.txt", "proposed")
			} else {
				first = a.edit("file", "", path, -1)
			}
			var edit editedMsg
			runCapturedEditor(t, a, first, func(ctx context.Context, loop func(func() tea.Cmd), edits <-chan editedMsg) error {
				if kind == "change" {
					select {
					case message := <-a.events:
						reply, ok := message.(toolReplyMsg)
						if !ok {
							return errors.New("expected actual Lua proposal")
						}
						loop(func() tea.Cmd {
							a.finishCall(reply)
							return a.changeAction("edit")
						})
					case <-ctx.Done():
						return ctx.Err()
					}
				}
				select {
				case edit = <-edits:
				case <-ctx.Done():
					return ctx.Err()
				}
				prepared, err := captureReady(ctx, a)
				if err != nil {
					return err
				}
				data, err := os.ReadFile(path)
				if err != nil || string(data) != "original" {
					return errors.New("editor wrote before actor authorization")
				}
				if _, err := os.Stat(edit.File.Path); err != nil {
					return errors.New("editor temp removed before durable outcome")
				}
				loop(func() tea.Cmd { return a.finishHistory(prepared) })
				applied, err := captureReady(ctx, a)
				if err != nil {
					return err
				}
				loop(func() tea.Cmd {
					cmd := a.finishHistory(applied)
					a.receiveCapturedEdit(edit, 16<<20, 128)
					a.finishHistory(applied)
					return cmd
				})
				if kind == "change" {
					return sent(ctx, seen, "the user changed your text")
				}
				return nil
			})

			history, err := a.Store.FileHistory(a.Session.ID)
			data, readErr := os.ReadFile(path)
			info, statErr := os.Stat(path)
			_, tempErr := os.Stat(edit.File.Path)
			status := "settled"
			if kind == "file" {
				status = "invalidated"
				if len(seen) != 0 || len(a.Session.Messages) != 1 || !strings.Contains(a.Session.Messages[0].Content, "read the files") {
					t.Fatal("historical editor woke the model or lost its generic notice")
				}
			}
			if err != nil || readErr != nil || statErr != nil || string(data) != "edited\n" || info.Mode().Perm() != 0o640 || !errors.Is(tempErr, os.ErrNotExist) || a.historyWork != nil || a.editorOrigin != nil || len(history.Records) != 1 || history.Records[0].Status != status {
				t.Fatalf("editor outcome mismatch: history=%+v data=%q errors=%v/%v/%v/%v", history, data, err, readErr, statErr, tempErr)
			}
		})
	}
}

func TestCapturedEditorReturnsLentProposalToChild(t *testing.T) {
	a, _ := changing(t, "manual")
	a.reading = true
	a.Config.Editor = []string{"sh", "-c", `printf 'edited\n' > "$1"`, "editor"}
	seen := modelCalls(a, func(all string) string {
		if strings.Contains(all, "the user changed your text") {
			return "noted"
		}
		return "```wraith-tool\n{\"tool\":\"extension\",\"name\":\"put\",\"arguments\":{\"path\":\"notes.txt\",\"content\":\"proposed\"}}\n```"
	})
	a.Prompt.Set("root draft")
	root := a.conversation
	child, first, err := a.startConversation(conversationSpec{Prompt: "write", Label: "scout"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var edit editedMsg
	runCapturedEditor(t, a, first, func(ctx context.Context, loop func(func() tea.Cmd), edits <-chan editedMsg) error {
	asking:
		for {
			select {
			case message := <-a.events:
				loop(func() tea.Cmd { _, cmd := a.Update(message); return cmd })
				if _, ok := message.(toolReplyMsg); ok {
					break asking
				}
			case <-ctx.Done():
				return ctx.Err()
			}
		}

		loop(func() tea.Cmd {
			a.runCommand("pending")
			if a.lent != child || child.popup == nil || child.popup.Kind != "change" {
				err = errors.New("child proposal did not lend its permission")
				return nil
			}
			return a.within(child, func() tea.Cmd { return a.changeAction("edit") })
		})
		if err != nil {
			return err
		}
		select {
		case edit = <-edits:
		case <-ctx.Done():
			return ctx.Err()
		}
		prepared, err := captureReady(ctx, a)
		if err != nil {
			return err
		}
		loop(func() tea.Cmd {
			if edit.owner != child || a.lent != nil || a.shown != root || a.editorOrigin.owner != child || a.editorOrigin.invalid {
				err = errors.New("unlending lost the original editor owner")
				return nil
			}
			return a.finishHistory(prepared)
		})
		if err != nil {
			return err
		}
		applied, err := captureReady(ctx, a)
		if err != nil {
			return err
		}
		loop(func() tea.Cmd { return a.finishHistory(applied) })
		return sent(ctx, seen, "the user changed your text")
	})

	history, err := a.Store.FileHistory(root.Session.ID)
	data, readErr := os.ReadFile(filepath.Join(a.Directory, "notes.txt"))
	saved, saveErr := a.Store.Load(child.Session.ID)
	if err != nil || readErr != nil || saveErr != nil || string(data) != "edited\n" || len(history.Records) != 1 || history.Records[0].Writer != child.Session.ID || history.Records[0].Status != "settled" || saved.FileHistory != root.Session.ID || a.Prompt.String() != "root draft" || len(root.Session.Messages) != 0 || a.lent != nil {
		t.Fatalf("child editor settlement mismatch: history=%+v errors=%v/%v/%v", history, err, readErr, saveErr)
	}
}

func TestCapturedEditorInputRevocationAndReplacement(t *testing.T) {
	for _, afterWrite := range []bool{false, true} {
		t.Run(map[bool]string{false: "input restored before authorization", true: "replacement after write"}[afterWrite], func(t *testing.T) {
			a, seen := changing(t, "manual")
			a.reading = true
			a.Config.Editor = []string{"sh", "-c", `printf 'edited\n' > "$1"`, "editor"}
			path := filepath.Join(a.Directory, "notes.txt")
			if err := os.WriteFile(path, []byte("original"), 0o600); err != nil {
				t.Fatal(err)
			}
			a.Session.Messages = []session.Message{(&session.Evidence{Target: path, Title: "changed notes.txt"}).Message()}
			var old editedMsg
			runCapturedEditor(t, a, a.edit("file", "", path, -1), func(ctx context.Context, loop func(func() tea.Cmd), edits <-chan editedMsg) error {
				select {
				case old = <-edits:
				case <-ctx.Done():
					return ctx.Err()
				}
				ready, err := captureReady(ctx, a)
				if err != nil {
					return err
				}
				if afterWrite {
					loop(func() tea.Cmd { return a.finishHistory(ready) })
					ready, err = captureReady(ctx, a)
					if err != nil {
						return err
					}
				}
				loop(func() tea.Cmd {
					if !afterWrite {
						before := a.Prompt.String()
						a.Prompt.Set("intervening draft")
						a.Update(tea.WindowSizeMsg{Width: 90, Height: 28})
						a.Prompt.Set(before)
						return a.finishHistory(ready)
					}
					replacement := a.edit("draft", "", "", -1)
					file, origin := a.editorFile, a.editorOrigin
					a.dispatchKeys(queuedKeysMsg{Owner: a.keyOwner(), Keys: []tea.KeyMsg{{Type: tea.KeyRunes, Runes: []rune("tail"), Paste: true}}})
					pending := a.editorDeferred
					a.finishHistory(ready)
					if !a.editing || a.editorFile != file || a.editorOrigin != origin || len(pending) != 1 || len(a.editorDeferred) != 1 || &a.editorDeferred[0] != &pending[0] {
						err = errors.New("old settlement consumed replacement editor")
					}
					return replacement
				})
				if err != nil {
					return err
				}
				if afterWrite {
					select {
					case <-edits:
						return settled(ctx, loop, func() bool { return strings.Contains(a.Prompt.String(), "tail") })
					case <-ctx.Done():
						return ctx.Err()
					}
				}
				ready, err = captureReady(ctx, a)
				if err != nil {
					return err
				}
				loop(func() tea.Cmd { return a.finishHistory(ready) })
				return nil
			})

			history, err := a.Store.FileHistory(a.Session.ID)
			data, _ := os.ReadFile(path)
			status, want := "cancelled", "original"
			if afterWrite {
				status, want = "invalidated", "edited\n"
				if strings.Replace(a.Prompt.String(), "tail", "", 1) != "edited\n" || a.editing || len(a.editorDeferred) != 0 {
					t.Fatalf("replacement editor did not complete normally: draft=%q notice=%s", a.Prompt.String(), a.notice)
				}
			} else if temp, err := os.ReadFile(old.File.Path); err != nil || string(temp) != "edited\n" {
				t.Fatal("revoked editor lost recovery text")
			}
			if err != nil || len(history.Records) != 1 || history.Records[0].Status != status || string(data) != want || len(seen) != 0 {
				t.Fatalf("stale editor changed outcome: %+v %q %v", history, data, err)
			}
		})
	}
}

func TestCapturedEditorWaitsWithFrozenText(t *testing.T) {
	a, seen := changing(t, "manual")
	a.reading = true
	a.Config.Terminal.Directory = a.Directory
	gate := filepath.Join(a.Directory, "release")
	if err := syscall.Mkfifo(gate, 0600); err != nil {
		t.Fatal(err)
	}
	release, err := os.OpenFile(gate, os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer release.Close()
	a.approve(proposal{Command: "read ready < release; printf command > command.txt", Background: true, Notify: true})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	a.startCapturedCommand(*a.proposal, 16<<20, 128)
	for range 2 {
		ready, err := captureReady(ctx, a)
		if err != nil {
			t.Fatal(err)
		}
		a.finishHistory(ready)
	}
	jobs := a.jobs.Snapshot()
	if len(jobs) != 1 {
		t.Fatal("actual command did not launch")
	}
	id := jobs[0].Record.ID
	a.Config.Editor = []string{"sh", "-c", `printf 'accepted' > "$1"`, "editor"}
	path := filepath.Join(a.Directory, "notes.txt")
	if err := os.WriteFile(path, []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	first := a.edit("file", "", path, -1)
	child := begin(t, a, conversationSpec{Prompt: "hold the shared history slot", Label: "history owner"})
	a.within(child, func() tea.Cmd { a.cancelAdmission(); return nil })
	if _, err := release.WriteString("ready\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := finished(ctx, a, id); err != nil {
		t.Fatal(err)
	}
	a.jobs.Close()

	var edited editedMsg
	runCapturedEditor(t, a, first, func(ctx context.Context, loop func(func() tea.Cmd), edits <-chan editedMsg) error {
		select {
		case edited = <-edits:
		case <-ctx.Done():
			return ctx.Err()
		}
		ready, err := captureReady(ctx, a)
		if err != nil {
			return err
		}
		loop(func() tea.Cmd {
			pending := a.pendingFileEdit
			if pending == nil || a.editing || a.editorFile != nil || a.historyWork.owner != child {
				err = errors.New("completed editor did not retain one unscheduled receipt")
				return nil
			}
			a.receiveCapturedEdit(edited, 16<<20, 128)
			if a.edit("file", "", path, -1) != nil || a.pendingFileEdit != pending {
				err = errors.New("another file editor replaced the waiting receipt")
			}
			return nil
		})
		if err != nil {
			return err
		}
		if err := os.WriteFile(edited.File.Path, []byte("newer recovery text"), 0o600); err != nil {
			return err
		}
		loop(func() tea.Cmd {
			cmd := a.finishHistory(ready)
			if a.historyWork == nil || a.historyWork.command == nil || a.historyWork.command.identity.action != id || a.pendingFileEdit == nil {
				err = errors.New("finished command did not precede the waiting editor")
			}
			return cmd
		})
		if err != nil {
			return err
		}
		ready, err = captureReady(ctx, a)
		if err != nil {
			return err
		}
		loop(func() tea.Cmd {
			cmd := a.finishHistory(ready)
			if a.historyWork == nil || a.historyWork.file == nil || a.historyWork.file.editor == nil || a.pendingFileEdit != nil {
				err = errors.New("saved command did not automatically release the original editor")
			}
			return cmd
		})
		if err != nil {
			return err
		}
		for range 2 {
			ready, err = captureReady(ctx, a)
			if err != nil {
				return err
			}
			loop(func() tea.Cmd { return a.finishHistory(ready) })
		}
		return nil
	})

	history, err := a.Store.FileHistory(a.Session.ID)
	data, _ := os.ReadFile(path)
	recovery, _ := os.ReadFile(edited.File.Path)
	if err != nil || len(history.Records) != 2 || history.Records[0].Action != id || history.Records[0].Status != "settled" || history.Records[1].Status != "invalidated" || string(data) != "accepted" || string(recovery) != "newer recovery text" || a.pendingFileEdit != nil || a.historyWork != nil || len(seen) != 0 {
		t.Fatalf("waiting edit lost its accepted text or newer recovery text: %+v %q/%q %v", history, data, recovery, err)
	}
}
