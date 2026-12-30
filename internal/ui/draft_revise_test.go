package ui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

func TestDraftRevisionWaitsForSubmittedInstructions(t *testing.T) {
	for _, when := range []string{"before final", "after final", "no submit", "cancel before final", "cancel after final", "save failure", "editor"} {
		t.Run(when, func(t *testing.T) {
			a := fixture(t)
			seen := replies(a, func(string) string { return "revised answer" })
			inspectRequest(t, a)
			a.partial.Content = "unfinished prose"
			a.Prompt.Set("existing draft")
			a.Prompt.Pos = 3
			a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'r'}, Alt: true})
			if a.inspection != nil || !a.streamStopped || a.decision == nil || !a.decision.revising || a.focus != "prompt" || a.Prompt.Mode != "insert" || a.Prompt.String() != "existing draft" || a.Prompt.Pos != 3 {
				t.Fatal("request change did not stop generation and preserve the draft")
			}
			if when != "after final" && when != "no submit" {
				a.Prompt.Set("use a smaller change")
				a.submit()
			}
			a.Prompt.Set("newer unsent words")
			root := a.Store.Root
			if when == "save failure" {
				blocked := filepath.Join(t.TempDir(), "blocked")
				if err := os.WriteFile(blocked, nil, 0600); err != nil {
					t.Fatal(err)
				}
				a.Store.Root = blocked
			}
			if when == "cancel before final" {
				a.runCommand("cancel")
			}
			if when == "editor" {
				a.Config.Editor = []string{"sh", "-c", "exit 0"}
				a.edit("environment", "requested output", -1)
			}
			finish(a, "", context.Canceled)
			if when == "cancel after final" {
				a.runCommand("cancel")
			}
			a.Update(tick(time.Now()))
			halted := strings.HasPrefix(when, "cancel") || when == "no submit" || when == "save failure" || when == "editor" || when == "after final"
			if halted && (a.busy || len(*seen) != 0) {
				t.Fatal("revision started without available, submitted instructions")
			}
			switch when {
			case "after final":
				a.Prompt.Set("use a smaller change")
				a.submit()
				a.Prompt.Set("newer unsent words")
			case "save failure":
				if !a.unsavedDecision() || a.Prompt.String() != "use a smaller change\n\nnewer unsent words" {
					t.Fatal("failed save did not restore revision words")
				}
				a.Store.Root = root
				a.Update(tick(time.Now()))
				if a.busy {
					t.Fatal("repaired storage restarted without explicit recovery")
				}
				a.submit()
				a.Prompt.Set("newer unsent words")
			case "editor":
				if !a.editing || a.editorFile == nil || len(a.queued) != 1 {
					t.Fatal("queued editor was discarded or failed to hold revision")
				}
				a.Update(editedMsg{owner: a.conversation, Kind: "environment", File: a.editorFile})
				a.Update(tick(time.Now()))
			case "cancel before final", "cancel after final":
				if a.Prompt.String() != "use a smaller change\n\nnewer unsent words" || len(a.queued) != 0 {
					t.Fatal("second cancellation lost the submitted revision")
				}
			}
			if when != "no submit" && !strings.HasPrefix(when, "cancel") {
				drain(t, a)
				if len(*seen) != 1 || strings.Count((*seen)[0], "the user asked for a different response") != 1 || strings.Count((*seen)[0], "use a smaller change") != 1 || strings.Index((*seen)[0], "the user asked") > strings.Index((*seen)[0], "use a smaller change") {
					t.Fatalf("revision context or call count wrong: %q", *seen)
				}
				if a.Prompt.String() != "newer unsent words" {
					t.Fatal("continuation consumed newer draft")
				}
			}
			saved, err := a.Store.Load(a.Session.ID)
			if err != nil || len(saved.Messages) < 2 || !saved.Messages[0].Interrupted || saved.Messages[1].Role != "notice" || !strings.Contains(saved.Messages[1].Content, "asked for a different response") || a.decision != nil {
				t.Fatalf("revision decision not saved after interrupted content: %+v, %v", saved.Messages, err)
			}
		})
	}
}

func TestDraftRevisionKeepsOffscreenOwnership(t *testing.T) {
	for _, outcome := range []string{"continue", "cancel before final", "cancel after final", "save failure"} {
		t.Run(outcome, func(t *testing.T) {
			a := fixture(t)
			seen := replies(a, func(string) string { return "answer" })
			owner := a.conversation
			c := begin(t, a, conversationSpec{Prompt: "look", Label: "scout"})
			ended(t, a, c)
			inspectRequest(t, a)
			a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'r'}, Alt: true})
			a.Prompt.Set("revision instructions")
			a.submit()
			a.watch(c.Session.ID)
			a.Prompt.Set("other draft")
			if outcome == "cancel before final" {
				a.runCommand("cancel")
			}
			root := a.Store.Root
			if outcome == "save failure" {
				blocked := filepath.Join(t.TempDir(), "blocked")
				if err := os.WriteFile(blocked, nil, 0600); err != nil {
					t.Fatal(err)
				}
				a.Store.Root = blocked
			}
			a.Update(streamMsg{owner: owner, Serial: owner.streamSerial, Final: true})
			if outcome == "cancel after final" {
				a.runCommand("cancel")
			}
			a.Update(tick(time.Now()))
			if outcome == "continue" {
				pump(t, a, "offscreen revision", func() bool { return !owner.busy && owner.admission == nil && len(owner.queued) == 0 })
				if len(*seen) != 2 || !strings.Contains((*seen)[1], "revision instructions") || owner.queuedDraft || len(owner.queued) != 0 {
					t.Fatal("successful offscreen revision failed to continue once")
				}
			} else {
				if outcome == "save failure" {
					a.Store.Root = root
					a.within(owner, func() tea.Cmd {
						if !a.saveDecision() {
							t.Fatal("explicit decision save failed")
						}
						return nil
					})
					a.Update(tick(time.Now()))
				}
				if owner.busy || owner.decision != nil || !owner.queuedDraft || len(owner.queued) != 1 || len(*seen) != 1 {
					t.Fatal("cancelled or recovered decision restarted offscreen words")
				}
			}
			if a.Prompt.String() != "other draft" {
				t.Fatal("offscreen revision changed shown draft")
			}
			a.watch("")
			want := "other draft"
			if outcome != "continue" {
				want = "revision instructions\n\n" + want
			}
			a.Update(tick(time.Now()))
			if owner.busy || owner.queuedDraft || a.Prompt.String() != want {
				t.Fatal("return failed to recover stopped revision exactly once")
			}
		})
	}
}

func TestDraftRevisionUsesSecondRenderedAction(t *testing.T) {
	for _, change := range []string{"current", "resize", "field", "clipped"} {
		t.Run(change, func(t *testing.T) {
			a := fixture(t)
			a.width, a.height = 100, 30
			m := inspectRequest(t, a)
			if change == "clipped" {
				a.width = 20
			}
			a.View()
			action := m.Preview.actions[1]
			if change == "clipped" {
				action.start = m.Preview.actions[0].end + 3
			}
			if change == "resize" {
				a.width++
			}
			if change == "field" {
				a.drafts.sources[0].projection.field = "arguments"
			}
			a.Update(tea.MouseMsg{X: action.start, Y: a.height - 1, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
			if change == "current" && (a.decision == nil || a.decision.reason != "revise") || change != "current" && a.decision != nil {
				t.Fatal("request-change click used a stale or clipped action")
			}
		})
	}
}
