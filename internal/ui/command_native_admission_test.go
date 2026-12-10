package ui

import (
	"net/http"
	"reflect"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// TestColonQuitAdmissionKeepsTheOriginalDraft records admitted input before shutdown or its unsent warning.
func TestColonQuitAdmissionKeepsTheOriginalDraft(t *testing.T) {
	for _, name := range []string{"q", "q!", "qa!", "wq"} {
		t.Run(name, func(t *testing.T) {
			a := fixture(t)
			draft := "  retain exact draft 雪\n"
			a.Prompt.Set(draft)
			submit := admissionInput(a, "colon", name)
			original := a.Prompt
			var historyAtClose []string
			var historyErr error
			a.cancel = func() { historyAtClose, historyErr = a.Store.Inputs(a.Directory) }
			cmd := submit()
			if a.commandMode || a.command != "" || a.Prompt != original {
				t.Fatal("colon admission replaced the draft or retained the ex command")
			}
			wantHistory := []string{"/" + name}
			if !reflect.DeepEqual(a.inputHistory, wantHistory) {
				t.Fatalf("admitted command history: %#v", a.inputHistory)
			}
			if name == "q" {
				if cmd != nil || a.Prompt.String() != draft || !strings.Contains(a.notice, "unsent draft") {
					t.Fatal("admitted q lost the unsent draft warning")
				}
				select {
				case <-a.done:
					t.Fatal("unsent warning shut down the workspace")
				default:
				}
				return
			}
			if cmd == nil {
				t.Fatalf("admitted close did not finish: %s", a.notice)
			}
			if _, ok := cmd().(tea.QuitMsg); !ok {
				t.Fatal("close did not return the quit message")
			}
			if historyErr != nil || !reflect.DeepEqual(historyAtClose, wantHistory) {
				t.Fatalf("input history was not persisted before shutdown: %#v, %v", historyAtClose, historyErr)
			}
			saved, err := a.Store.Load(a.Session.ID)
			if name != "wq" {
				if err == nil || a.Prompt.String() != "" {
					t.Fatalf("a conversation with nothing said and its draft discarded was kept: %q", saved.Draft)
				}
				return
			}
			if err != nil || saved.Draft != draft || a.Prompt.String() != draft {
				t.Fatalf("close used the ex entry instead of the original draft: %q, %v", saved.Draft, err)
			}
		})
	}
}

// TestColonWriteAdmissionSendsTheOriginalPrompt keeps ex history ahead of the prompt it submits.
func TestColonWriteAdmissionSendsTheOriginalPrompt(t *testing.T) {
	for _, name := range []string{"w", "w!"} {
		t.Run(name, func(t *testing.T) {
			a := fixture(t)
			a.Prompt.Set("  intended prompt 雪\n")
			a.Client.HTTP.Transport = transport(func(*http.Request) (*http.Response, error) {
				return response(`{"done":true,"message":{"content":"received"}}`), nil
			})
			submit := admissionInput(a, "colon", name)
			submit()
			drain(t, a)
			if a.commandMode || a.command != "" || a.Prompt.String() != "" {
				t.Fatal("write did not consume the ex command and send its existing prompt")
			}
			saved, err := a.Store.Load(a.Session.ID)
			if err != nil || len(saved.Messages) != 2 || saved.Messages[0].Content != "intended prompt 雪" {
				t.Fatalf("write sent the wrong input: %+v, %v", saved.Messages, err)
			}
			history, err := a.Store.Inputs(a.Directory)
			if err != nil || !reflect.DeepEqual(history, []string{"/" + name, "intended prompt 雪"}) {
				t.Fatalf("ex admission history did not precede native prompt submission: %#v, %v", history, err)
			}
		})
	}
}
