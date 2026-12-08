package ui

import (
	"net/http"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/session"
)

// TestEmptyModificationStaysInItsDialog never turns a request into draft text that can be lost.
func TestEmptyModificationStaysInItsDialog(t *testing.T) {
	a := fixture(t)
	a.approve(proposal{Command: "printf original", Text: "printf original", Reason: "inspect output", Continue: true})
	a.approvalAction("modify")
	a.menuKey(tea.KeyMsg{Type: tea.KeyEnter})

	if a.busy || a.popup == nil || a.popup.Kind != "modify-command" || a.proposal == nil || a.Prompt.String() != "" || !strings.Contains(a.notice, "describe the change") {
		t.Fatalf("an empty change request left its dialog or touched the draft: %q", a.notice)
	}
}

// TestModificationWaitsInTheDraftWithItsRequestPending keeps the request until the words are sent:
// giving the draft up brings the approval back.
func TestModificationWaitsInTheDraftWithItsRequestPending(t *testing.T) {
	a := fixture(t)
	a.loading = true
	a.Prompt.Set("retain existing draft")
	a.approve(proposal{Command: "printf original", Reason: "inspect output", Continue: true})
	a.approvalAction("modify")
	a.menuKey(key("use json output"))
	a.menuKey(tea.KeyMsg{Type: tea.KeyEnter})

	if a.executing || a.Prompt.String() != "use json output\nretain existing draft" {
		t.Fatalf("the change request is not the user's words beside their draft: %q", a.Prompt.String())
	}
	if len(a.Session.Messages) != 0 || a.proposal == nil || a.held == nil || a.popup != nil {
		t.Fatal("a change request that could not be sent yet was sent, or lost its request")
	}

	a.loading = false
	a.Prompt.Set("")
	a.lastKey = time.Now().Add(-2 * time.Second)
	a.Update(tick(time.Now()))
	if a.popup == nil || a.popup.Kind != "approval" || a.proposal == nil || a.proposal.revising {
		t.Fatal("giving the draft up did not bring the approval back")
	}
}

// TestModificationReachesTheModelAsANoticeAndTheUsersWords frames the harness's part as the harness's.
func TestModificationReachesTheModelAsANoticeAndTheUsersWords(t *testing.T) {
	a := fixture(t)
	a.Client.HTTP.Transport = transport(func(*http.Request) (*http.Response, error) {
		return response(`{"done":true,"message":{"role":"assistant","content":"changed"}}`), nil
	})
	a.generation, a.agentStopped = session.ID(), false
	a.approve(proposal{Command: "printf original", Reason: "inspect output", Continue: true})
	a.approvalAction("modify")
	a.menuKey(key("use json output"))
	a.menuKey(tea.KeyMsg{Type: tea.KeyEnter})
	drain(t, a)

	m := a.Session.Messages
	if len(m) != 3 || !m[0].Notice() || m[0].Content != "the user did not run this request and asks for a change to it in the next message. command: printf original" || m[1].Role != "user" || m[1].Content != "use json output" || m[2].Content != "changed" {
		t.Fatalf("the change request is not a notice and the user's own words: %+v", m)
	}
	if a.proposal != nil || a.held != nil {
		t.Fatal("the request is still pending after its change was sent")
	}
}

func TestModificationCursorTracksInsertionPoint(t *testing.T) {
	for name, text := range map[string]string{"empty": "", "ascii": "dont we fir", "wide": "change 界", "scrolled": strings.Repeat("x", 120)} {
		t.Run(name, func(t *testing.T) {
			a := fixture(t)
			a.width, a.height = 80, 30
			a.approve(proposal{Command: "printf original", Reason: "inspect output"})
			a.approvalAction("modify")
			a.menuKey(key(text))
			p := a.Config.Palette()
			cursor := "\x1b[" + color(p.BG, false) + ";" + color(p.Accent, true) + "m"

			for _, mode := range []string{"insert", "normal"} {
				if mode == "normal" {
					a.menuKey(tea.KeyMsg{Type: tea.KeyEsc})
				}

				found := false
				for _, line := range a.menuFrame() {
					before, after, ok := strings.Cut(line, cursor)
					if !ok {
						continue
					}
					found = true
					column := ansi.StringWidth(text)
					cell := " "
					if mode == "normal" && text != "" {
						runes := []rune(text)
						cell = string(runes[len(runes)-1])
						column -= ansi.StringWidth(cell)
					}

					if got := ansi.StringWidth(before) - 1; got != min(column, 71) {
						t.Fatalf("%s cursor column %d, want %d", mode, got, min(column, 71))
					}

					if !strings.HasPrefix(after, cell+"\x1b[") {
						t.Fatalf("%s cursor covers %q, want %q", mode, ansi.Strip(after), cell)
					}
				}

				if !found {
					t.Fatalf("%s cursor missing", mode)
				}
			}
		})
	}
}
