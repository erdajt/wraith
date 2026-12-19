package ui

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/session"
)

func TestHistoricalPromptEditorKeepsSavedDraftUnsent(t *testing.T) {
	for _, state := range []string{"saved", "blank", "unsaved", "failed", "draft", "reload", "session", "owner", "save", "prepare"} {
		t.Run(state, func(t *testing.T) {
			a := fixture(t)
			seen := modelCalls(a, func(string) string { return "explicit answer" })
			a.Session.Messages = []session.Message{{Role: "user", Content: "selected prompt"}, {Role: "assistant", Content: "later reply"}}
			original := a.Session.ID
			a.Prompt.Set("retained original draft")
			saved := "edited 界é\nsecond line\n"
			if state == "blank" {
				saved = ""
			}
			script := `printf '%s' "$1" > "$2"`
			if state == "failed" {
				script += "; exit 3"
			} else if state == "unsaved" {
				script = "exit 0"
			}
			a.Config.Editor = []string{"sh", "-c", script, "editor", saved}
			if state == "prepare" {
				a.Config.Editor = nil
			}

			a.confirmFork(0)
			request := a.popup.Fork
			a.popup.Index = 1
			a.key(tea.KeyMsg{Type: tea.KeyEnter})
			if request.editor || a.popup == nil || a.popup.Kind != "fork-draft-preview" {
				t.Fatal("editor intent mutated the original request or bypassed draft preview")
			}
			a.key(key(":"))
			a.key(key("q"))
			a.key(tea.KeyMsg{Type: tea.KeyEnter})
			a.popup.Index = len(a.popup.Items) - 1
			cmd := a.key(tea.KeyMsg{Type: tea.KeyEnter})
			branch, target, storage := a.Session.ID, a.conversation, a.Store
			if branch == original || a.Prompt.String() != "selected prompt" {
				t.Fatal("editor choice did not install the selected prompt branch")
			}
			if state == "prepare" {
				if a.editing || a.editorFile != nil || !strings.Contains(a.notice, "editor is empty") {
					t.Fatal("failed editor preparation lost its error or launched editing")
				}
			} else {
				if cmd == nil || !a.editing || a.editorFile == nil {
					t.Fatalf("configured editor did not prepare: %s", a.notice)
				}
				file := a.editorFile.Path
				switch state {
				case "draft":
					a.Prompt.Set("newer input")
				case "reload":
					a.resetPrompt(a.Prompt.String())
				case "session":
					a.Session.ID = session.ID()
				case "owner":
					a.show(&conversation{Session: session.New(a.Config.Model)})
				case "save":
					a.Store.Root = t.TempDir() + "/blocked"
					if err := os.WriteFile(a.Store.Root, []byte("file"), 0600); err != nil {
						t.Fatal(err)
					}
				}
				input, current := a.Prompt, a.Session.ID

				runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
					if err := settled(ctx, loop, func() bool { return !a.editing }); err != nil {
						return err
					}
					loop(func() tea.Cmd { _, next := a.Update(tick(time.Now())); return next })
					return settled(ctx, loop, func() bool { return !a.busy })
				}, strings.NewReader(""))
				if len(seen) != 0 || a.Prompt != input || a.Session.ID != current || len(a.Session.Messages) != 0 {
					t.Fatal("editor result sent a prompt or replaced newer ownership")
				}
				retained := state != "saved" && state != "blank" && state != "unsaved"
				_, err := os.Stat(file)
				if retained && (err != nil || !strings.Contains(target.notice, file)) || !retained && !os.IsNotExist(err) {
					t.Fatalf("editor result retention mismatch: %v, %s", err, target.notice)
				}
				if retained {
					content, err := os.ReadFile(file)
					if err != nil || string(content) != saved {
						t.Fatalf("retained edit lost saved text: %q, %v", content, err)
					}
				}
			}

			old, err := storage.Load(original)
			if err != nil || old.Draft != "retained original draft" || len(old.Messages) != 2 {
				t.Fatal("editor path lost original draft or history")
			}
			want := "selected prompt"
			if state == "saved" || state == "blank" {
				want = saved
			}
			stored, err := storage.Load(branch)
			if err != nil || stored.Draft != want || len(stored.Messages) != 0 {
				t.Fatalf("branch draft was not durable: %+v, %v", stored, err)
			}
			if state == "draft" {
				want = "newer input"
			}
			if a.Prompt.String() != want {
				t.Fatalf("draft = %q; want %q", a.Prompt.String(), want)
			}

			if state == "saved" {
				a.submit()
				drain(t, a)
				if len(seen) != 1 || len(a.Session.Messages) != 2 || a.Session.Messages[0].Content != strings.TrimSpace(saved) {
					t.Fatal("explicit send did not submit the edited draft exactly once")
				}
				request := <-seen
				if !strings.Contains(request, strings.TrimSpace(saved)) || strings.Contains(request, "later reply") || strings.Contains(request, "retained original draft") {
					t.Fatalf("provider request lost edited text or included later history: %q", request)
				}
			}
		})
	}
}

func TestDeferredHistoricalEditorRejectsNewInput(t *testing.T) {
	a, _ := answering(t)
	a.Prompt.Set("selected prompt")
	if a.edit("draft", "", "", -1) != nil || len(a.deferred) != 1 {
		t.Fatal("editor did not wait for the current response")
	}

	a.Prompt.Set("")
	finish(a, "finished reply", nil)
	if a.editing || a.editorFile != nil || a.Prompt.String() != "" || !strings.Contains(a.notice, "draft changed") {
		t.Fatal("deferred editor accepted changed input")
	}
}
