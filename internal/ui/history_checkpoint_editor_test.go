package ui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/session"
)

func TestBackgroundCheckpointIncludesEditorAcceptedDuringItsRead(t *testing.T) {
	a, _ := changing(t, "manual")
	a.reading = true
	a.Config.Editor = []string{"sh", "-c", `printf 'edited\n' > "$1"`, "editor"}
	a.Prompt.Set("root draft")
	root := a.conversation
	path := filepath.Join(a.Directory, "notes.txt")
	if err := os.WriteFile(path, []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	first := a.edit("file", "", path, -1)
	if first == nil || !a.editing {
		t.Fatal("the actual file editor did not open")
	}

	child, _, err := a.startConversation(conversationSpec{Prompt: "background words", Label: "scout"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ready, err := captureReady(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	if ready.operation.owner != child || ready.operation.intent == nil || a.pendingFileEdit != nil || len(a.capturedJobs) != 0 || len(a.jobs.Snapshot()) != 0 {
		t.Fatal("the held prompt read did not precede every file writer")
	}
	history, err := a.Store.FileHistory(root.Session.ID)
	if err != nil || len(history.Records) != 0 || history.Restore != nil {
		t.Fatalf("the prompt read already contained unresolved file history: %+v, %v", history, err)
	}

	var edited editedMsg
	var checkpoint session.FileCheckpoint
	runCapturedEditor(t, a, first, func(ctx context.Context, loop func(func() tea.Cmd), edits <-chan editedMsg) error {
		select {
		case edited = <-edits:
		case <-ctx.Done():
			return ctx.Err()
		}
		var failure error
		loop(func() tea.Cmd {
			if a.pendingFileEdit == nil || a.pendingFileEdit.file.editor.message.File != edited.File || a.editing || a.historyWork != ready.operation || len(a.capturedJobs) != 0 || len(a.jobs.Snapshot()) != 0 {
				failure = errors.New("actual editor completion did not wait behind the child's original prompt read")
				return nil
			}
			_, cmd := a.Update(ready)
			saved, err := a.Store.Load(child.Session.ID)
			if err != nil || len(saved.Messages) != 1 || saved.Messages[0].Content != "background words" || saved.Messages[0].Checkpoint == nil {
				failure = fmt.Errorf("background prompt was not saved once: %+v, %v", saved, err)
				return cmd
			}
			checkpoint = *saved.Messages[0].Checkpoint
			if checkpoint.Unavailable != "file-writers-active" || checkpoint.Root != root.Session.ID || checkpoint.Boundary != history.Next {
				failure = fmt.Errorf("accepted editor was omitted from the saved checkpoint: %+v", checkpoint)
			}
			if a.pendingFileEdit != nil || a.historyWork == nil || a.historyWork.file == nil || a.historyWork.file.editor.message.File != edited.File {
				failure = errors.New("prompt publication did not transfer the original editor receipt into capture")
			}
			return cmd
		})
		if failure != nil {
			return failure
		}
		data, err := os.ReadFile(path)
		if err != nil || string(data) != "original" {
			return errors.New("editor changed the target before its capture was authorized")
		}

		for {
			select {
			case message := <-a.events:
				done := false
				loop(func() tea.Cmd {
					_, cmd := a.Update(message)
					done = a.historyWork == nil && a.pendingFileEdit == nil && a.editorOrigin == nil && !child.busy
					return cmd
				})
				if done {
					return nil
				}
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	})

	saved, saveErr := a.Store.Load(child.Session.ID)
	history, historyErr := a.Store.FileHistory(root.Session.ID)
	data, readErr := os.ReadFile(path)
	_, tempErr := os.Stat(edited.File.Path)
	if saveErr != nil || len(saved.Messages) == 0 || saved.Messages[0].Checkpoint == nil || *saved.Messages[0].Checkpoint != checkpoint {
		t.Fatalf("settling the editor upgraded or replaced the saved checkpoint: %+v, %v", saved, saveErr)
	}
	if historyErr != nil || len(history.Records) != 1 || history.Records[0].Kind != "editor" || history.Records[0].Status != "invalidated" || history.Records[0].Writer != root.Session.ID || readErr != nil || string(data) != "edited\n" || !errors.Is(tempErr, os.ErrNotExist) {
		t.Fatalf("accepted editor did not settle once: %+v, %q, %v/%v/%v", history, data, historyErr, readErr, tempErr)
	}
	if a.shown != root || a.Prompt.String() != "root draft" {
		t.Fatal("background admission or editor settlement replaced the shown draft")
	}
}
