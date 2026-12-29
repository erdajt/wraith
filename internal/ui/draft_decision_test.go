package ui

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/contextual"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/session"
)

func TestDraftRejectBlocksLateSuccess(t *testing.T) {
	for _, mode := range []string{"manual", "auto", "blocks", "dangerous"} {
		t.Run(mode, func(t *testing.T) {
			a := fixture(t)
			a.Config.Execution.Mode = mode
			if mode == "dangerous" {
				a.Config.Execution.Mode, a.dangerous = "manual", true
			}
			inspectRequest(t, a)
			a.partial.Content = "looking"
			queue(t, a, "earlier words")
			a.Prompt.Set("newer words")
			cancelled := false
			a.cancel = func() { cancelled = a.streamStopped && a.decision != nil }
			a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'x'}, Alt: true})
			if !cancelled || a.inspection != nil || a.focus != "prompt" || a.Prompt.String() != "earlier words\n\nnewer words" {
				t.Fatal("rejection did not set the barrier before cancellation or preserve input")
			}
			a.Update(streamMsg{Serial: a.streamSerial, Chunk: ollama.Response{Message: session.Message{Content: "late delta"}}})
			if a.partial.Content != "looking" {
				t.Fatal("late delta passed stop barrier")
			}
			late := "```wraith-run\n{\"command\":\"printf unwanted\",\"reason\":\"late\"}\n```"
			if request, err := contextual.RequestedCommand(late); err != nil || request == nil {
				t.Fatalf("invalid late command fixture: %v", err)
			}
			a.Update(streamMsg{Serial: a.streamSerial, Final: true, Chunk: said(late)})
			if a.busy || !a.agentStopped || a.proposal != nil || a.taken() != nil || a.made() != nil || len(a.jobs.Snapshot()) != 0 {
				t.Fatal("late successful response admitted an action")
			}
			saved, err := a.Store.Load(a.Session.ID)
			if err != nil || len(saved.Messages) != 2 || !saved.Messages[0].Interrupted || saved.Messages[0].Call != nil || saved.Messages[1].Role != "notice" || !strings.Contains(saved.Messages[1].Content, "rejected") || a.decision != nil {
				t.Fatalf("decision was not saved after the interrupted reply: %+v, %v", saved.Messages, err)
			}
		})
	}
}

func TestDraftRejectUsesRenderedSource(t *testing.T) {
	for _, change := range []string{"current", "retry", "field", "completed", "resize", "outside", "mouse disabled", "clipped"} {
		t.Run(change, func(t *testing.T) {
			a := fixture(t)
			a.width, a.height = 100, 30
			m := inspectRequest(t, a)
			if change == "clipped" {
				a.width = 5
			}
			a.View()
			x := 2
			switch change {
			case "retry":
				a.startDrafts(a.drafts)
			case "field":
				a.drafts.sources[0].projection.field = "arguments"
			case "completed":
				a.endDrafts("generated", "")
				a.busy = false
			case "resize":
				a.width++
			case "outside":
				x = m.Preview.actions[0].end
			case "mouse disabled":
				a.Config.Appearance.Mouse = false
			}
			a.Update(tea.MouseMsg{X: x, Y: a.height - 1, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
			if (a.decision != nil) != (change == "current") {
				t.Fatalf("footer decided the wrong source: %s", change)
			}
		})
	}
}

func TestDraftDecisionRemappingPreservesTextInput(t *testing.T) {
	for _, reason := range []string{"reject", "revise"} {
		for _, input := range []string{"", "V", "/", ":", "f", "2"} {
			for _, modified := range []bool{false, true} {
				a := fixture(t)
				m := inspectRequest(t, a)
				a.feedInput(input)
				k := key("x")
				a.Config.Keys["preview_"+reason] = "x"
				if modified {
					k = tea.KeyMsg{Type: tea.KeyF2}
					a.Config.Keys["preview_"+reason] = "f2"
				}
				a.Update(k)
				want := modified || input == "" || input == "V"
				if (a.decision != nil) != want {
					t.Fatalf("input %q, modified %v: wrong action eligibility", input, modified)
				}
				if want && a.decision.reason != reason {
					t.Fatal("remapped preview key dispatched the other decision")
				}
				if !want && a.inspection != m {
					t.Fatal("ordinary text closed preview")
				}
			}
		}
	}
}

func TestDraftRejectSaveFailureBlocksContinuation(t *testing.T) {
	a := fixture(t)
	seen := requests(a)
	inspectRequest(t, a)
	a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'x'}, Alt: true})
	root := a.Store.Root
	blocked := filepath.Join(t.TempDir(), "blocked")
	if err := os.WriteFile(blocked, nil, 0600); err != nil {
		t.Fatal(err)
	}
	a.Store.Root = blocked
	a.Update(streamMsg{Serial: a.streamSerial, Final: true})
	if !a.unsavedDecision() || len(a.Session.Messages) != 1 || a.Session.Messages[0].Role != "notice" {
		t.Fatal("native-only cancellation lost its decision")
	}
	a.Prompt.Set("retained")
	a.submit()
	a.sessionCommand("retry", "")
	a.resume(a.Session.ID)
	if a.Prompt.String() != "retained" || len(a.Session.Messages) != 1 || !a.unsavedDecision() {
		t.Fatal("failed explicit recovery changed input/history")
	}
	a.Store.Root = root
	a.owedAfter = time.Now().Add(-time.Hour)
	a.Config.Tips = !a.Config.Tips
	a.queued = []string{"queued offscreen"}
	for _, launch := range []func() tea.Cmd{a.syncJobs, a.continueEvidence, a.startChat, a.startCompact, a.settle} {
		launch()
		if a.busy || a.ended || len(*seen) != 0 || !a.unsavedDecision() {
			t.Fatal("unsaved decision allowed autonomous continuation or owner disposal")
		}
	}
	a.queued = nil
	a.sessionCommand("retry", "")
	drain(t, a)
	saved, err := a.Store.Load(a.Session.ID)
	if err != nil || a.decision != nil || len(*seen) != 1 || saved.Messages[0].Role != "notice" || a.Prompt.String() != "retained" {
		t.Fatalf("retry failed to preserve and save decision: %d calls, %v", len(*seen), err)
	}
}

func TestDraftRejectExitWaitsForDecision(t *testing.T) {
	a := fixture(t)
	inspectRequest(t, a)
	a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'x'}, Alt: true})
	a.Prompt.Set("draft")
	if cmd := a.closeWorkspace(closeRequest{All: true, Force: true}); cmd != nil || a.Prompt.String() != "draft" || !strings.Contains(a.notice, "stopping") {
		t.Fatal("forced quit discarded native-only cancellation or draft before drain")
	}
	a.Update(streamMsg{Serial: a.streamSerial, Final: true})
	if cmd := a.closeWorkspace(closeRequest{All: true, Force: true}); cmd == nil {
		t.Fatal("saved rejection prevented explicit quit")
	}
}

func TestDraftRejectRespectsUserMapping(t *testing.T) {
	a := pluginFixture(t, `wraith.keymap.set("output.normal", "<A-x>", { keys = "j" })`)
	m := inspectRequest(t, a)
	a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'x'}, Alt: true})
	if a.decision != nil || a.inspection != m || m.Preview.cursorRow() != 1 {
		t.Fatal("preview action overrode the user's output mapping")
	}
}

func TestDraftRejectKeepsUnsavedBackgroundOwnerOnExit(t *testing.T) {
	a := fixture(t)
	a.Client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
		<-r.Context().Done()
		return nil, r.Context().Err()
	})
	c := begin(t, a, conversationSpec{Prompt: "inspect", Label: "scout"})
	admitted(t, a, c)
	a.watch(c.Session.ID)
	inspectRequest(t, a)
	a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'x'}, Alt: true})
	a.watch("")
	a.Prompt.Set("home draft")
	root := a.Store.Root
	blocked := filepath.Join(t.TempDir(), "blocked")
	if err := os.WriteFile(blocked, nil, 0600); err != nil {
		t.Fatal(err)
	}
	a.Store.Root = blocked
	pump(t, a, "cancelled agent save", func() bool { return !c.busy })
	a.Update(tick(time.Now()))
	if c.decision == nil || !c.decision.recorded || c.ended || a.background[c.Session.ID] != c {
		t.Fatal("unsaved agent was disposed after its cancellation")
	}
	if cmd := a.closeWorkspace(closeRequest{All: true, Force: true}); cmd != nil || a.Prompt.String() != "home draft" || !strings.Contains(a.notice, "session remains open") || c.ended {
		t.Fatal("failed offscreen save did not keep workspace and draft open")
	}
	a.watch(c.Session.ID)
	if a.shown != c {
		t.Fatal("unsaved background owner is no longer watchable")
	}
	a.Prompt.Set("agent draft")
	a.submit()
	if a.Prompt.String() != "agent draft" || len(c.queued) != 0 {
		t.Fatal("watched-agent submission consumed words before saving the decision")
	}
	a.watch("")
	a.Store.Root = root
	if cmd := a.closeWorkspace(closeRequest{All: true, Force: true}); cmd == nil {
		t.Fatal("explicit quit could not recover the background decision save")
	}
	saved, err := a.Store.Load(c.Session.ID)
	if err != nil || c.decision != nil || len(saved.Messages) != 2 || saved.Messages[1].Role != "notice" {
		t.Fatalf("offscreen decision was not saved once: %+v, %v", saved.Messages, err)
	}
}
