package ui

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/session"
)

// TestSavedPromptEditIsSent sends a draft the user saved in the external editor and keeps every other ending unsent.
func TestSavedPromptEditIsSent(t *testing.T) {
	for _, test := range []struct {
		name, saved, draft string
		key, fail, sent    bool
	}{
		{name: "saved", saved: "edited in the editor", sent: true},
		{name: "blank", saved: " \n", draft: " \n"},
		{name: "unsaved", draft: "draft"},
		{name: "saved from the key", key: true, saved: "edited in the editor", sent: true},
		{name: "unsaved from the key", key: true, draft: "draft"},
		{name: "failed", saved: "edited in the editor", fail: true, draft: "draft"},
	} {
		t.Run(test.name, func(t *testing.T) {
			a := fixture(t)
			a.Client.HTTP.Transport = transport(func(*http.Request) (*http.Response, error) {
				b, _ := json.Marshal(ollama.Response{Done: true, Message: session.Message{Role: "assistant", Content: "answer"}})
				return response(string(b)), nil
			})
			a.Prompt.Set("draft")
			var opened tea.Cmd
			if test.key {
				_, opened = a.Update(tea.KeyMsg{Type: tea.KeyCtrlE})
			} else {
				opened = a.runCommand("edit")
			}
			if opened == nil || !a.editing || a.editorFile == nil {
				t.Fatalf("editor did not open: %s", a.notice)
			}

			result := editedMsg{Kind: "prompt", File: a.editorFile}
			if test.saved != "" {
				if err := os.WriteFile(result.File.Path, []byte(test.saved), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if test.fail {
				result.Err = errors.New("editor failed")
			}
			a.Update(result)
			if test.sent {
				admitted(t, a, a.conversation)
			}

			messages := a.Session.Messages
			if !test.sent {
				if len(messages) != 0 || a.busy || a.Prompt.String() != test.draft {
					t.Fatalf("unsent ending changed the chat: %d messages, draft %q, %s", len(messages), a.Prompt.String(), a.notice)
				}
				return
			}
			if len(messages) == 0 || messages[0].Role != "user" || messages[0].Content != test.saved || a.Prompt.String() != "" {
				t.Fatalf("saved draft was not sent: %+v, draft %q, %s", messages, a.Prompt.String(), a.notice)
			}
			drain(t, a)
			if last := a.Session.Messages[len(a.Session.Messages)-1]; last.Role != "assistant" || last.Content != "answer" {
				t.Fatalf("sent draft was not answered: %+v", last)
			}
		})
	}
}

// TestSavedPromptEditKeepsTheCursor and the mode the draft was left in.
func TestSavedPromptEditKeepsTheCursor(t *testing.T) {
	a := fixture(t)
	a.Prompt.Set("first line\nlast line")
	a.Prompt.Mode, a.Prompt.Pos = "normal", 2
	if a.runCommand("edit") == nil {
		t.Fatal(a.notice)
	}
	if err := os.WriteFile(a.editorFile.Path, []byte("first line\nmore\nlast line\n"), 0600); err != nil {
		t.Fatal(err)
	}
	saves(t, a, editedMsg{Kind: "prompt", File: a.editorFile})
	if a.Prompt.String() != "first line\nmore\nlast line\n" || a.Prompt.Mode != "normal" || a.Prompt.Pos != 2 {
		t.Fatalf("%q in %s at %d", a.Prompt.String(), a.Prompt.Mode, a.Prompt.Pos)
	}
}
