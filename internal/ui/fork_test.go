package ui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/session"
)

func confirmDraftFork(t *testing.T, a *App, index int) {
	t.Helper()
	a.confirmFork(index)
	if a.popup == nil || a.popup.Kind != "fork" {
		t.Fatalf("fork choice missing: %s", a.notice)
	}
	a.key(tea.KeyMsg{Type: tea.KeyEnter})
	if a.popup != nil && a.popup.Kind == "fork-draft-preview" {
		a.key(key(":"))
		a.key(key("q"))
		a.key(tea.KeyMsg{Type: tea.KeyEnter})
		a.popup.Index = len(a.popup.Items) - 1
		a.key(tea.KeyMsg{Type: tea.KeyEnter})
	}
}

func TestUserEditForksOnlyAfterConfirmation(t *testing.T) {
	a := fixture(t)
	a.Session.Messages = []session.Message{{Role: "user", Content: "first"}, {Role: "assistant", Content: "reply"}, {Role: "user", Content: "revise me"}, {Role: "assistant", Content: "newer reply"}}
	a.Session.Draft = "unrelated saved draft"
	a.Session.FileHistory = a.Session.ID
	a.selected = 2
	original := a.Session.ID
	a.editResponse()

	if a.popup == nil || a.popup.Kind != "fork" || a.Session.ID != original {
		t.Fatal("edit skipped confirmation")
	}

	a.key(tea.KeyMsg{Type: tea.KeyEsc})

	if len(a.Session.Messages) != 4 || a.Prompt.String() != "" {
		t.Fatal("decline changed conversation")
	}

	a.editResponse()
	a.key(tea.KeyMsg{Type: tea.KeyEnter})

	if a.Session.ID == original || len(a.Session.Messages) != 2 || a.Prompt.String() != "revise me" || a.focus != "prompt" || a.Prompt.Mode != "normal" {
		t.Fatal("confirmed edit did not restore draft at fork point")
	}

	saved, err := a.Store.Load(original)
	if err != nil || saved.FileHistory != original || len(saved.Messages) != 4 || saved.Draft != "unrelated saved draft" {
		t.Fatal("original branch lost")
	}

	branch, err := a.Store.Load(a.Session.ID)
	if err != nil || branch.FileHistory != "" || branch.Draft != "revise me" {
		t.Fatal("fork did not persist its own editable draft")
	}
	a.Prompt.Set("")
	a.resume(branch.ID)
	if a.Prompt.String() != "revise me" {
		t.Fatal("resuming fork lost the selected prompt")
	}

	if a.busy {
		t.Fatal("fork sent the prompt before editing")
	}
}

func TestSentPromptEditPreservesCurrentDraftAndRequiresConfirmation(t *testing.T) {
	a := fixture(t)
	requests := replies(a, func(string) string { return "unexpected reply" })
	a.Directory = t.TempDir()
	a.Session.Directory = a.Directory
	path := filepath.Join(a.Directory, "keep.txt")
	if err := os.WriteFile(path, []byte("user's current file\n"), 0640); err != nil {
		t.Fatal(err)
	}

	a.Session.Messages = []session.Message{{Role: "user", Content: "selected prompt"}, {Role: "assistant", Content: "later reply"}}
	original := a.Session.ID
	a.Prompt.Set("my unsent draft\n界é")
	id := queryMessageID(t, a, 0)
	a.runAction("message.jump", id)
	a.key(tea.KeyMsg{Type: tea.KeyEnter})
	if a.popup == nil || a.popup.Kind != "fork" {
		t.Fatal("Enter on a user message did not open edit choices")
	}
	a.key(tea.KeyMsg{Type: tea.KeyEnter})
	if a.popup == nil || a.popup.Preview == nil || a.popup.Preview.readers[0].Buffer.String() != a.Prompt.String() {
		t.Fatal("current draft was not previewed before replacement")
	}
	a.key(key(":"))
	a.key(key("q"))
	a.key(tea.KeyMsg{Type: tea.KeyEnter})
	if a.popup == nil || a.popup.Kind != "fork-draft" || a.popup.Index != 0 {
		t.Fatal("preview did not return to default cancellation")
	}
	a.key(tea.KeyMsg{Type: tea.KeyEnter})
	if a.Session.ID != original || a.Prompt.String() != "my unsent draft\n界é" {
		t.Fatal("default choice lost the current draft")
	}
	a.runAction("message.edit", id)
	if a.popup == nil || a.popup.Kind != "fork" {
		t.Fatal("named edit action did not open the same choices")
	}
	a.key(tea.KeyMsg{Type: tea.KeyEsc})
	confirmDraftFork(t, a, 0)
	saved, err := a.Store.Load(original)
	if err != nil || saved.Draft != "my unsent draft\n界é" || len(saved.Messages) != 2 {
		t.Fatalf("original draft/history lost: %+v, %v", saved, err)
	}
	branch, err := a.Store.Load(a.Session.ID)
	if err != nil || branch.ID == original || branch.Draft != "selected prompt" || len(branch.Messages) != 0 || a.busy || a.pendingAgent {
		t.Fatalf("branch not saved as an unsent draft: %+v, %v", branch, err)
	}
	a.Update(tick(time.Now()))
	drain(t, a)
	content, err := os.ReadFile(path)
	if err != nil || string(content) != "user's current file\n" {
		t.Fatalf("keep-files edit changed working file: %q, %v", content, err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0640 || len(*requests) != 0 || len(a.Session.Messages) != 0 || a.Prompt.String() != branch.Draft {
		t.Fatal("fork changed file mode, draft, or started generation after settling")
	}
}

func TestSentPromptEditRejectsChangedInputAfterStop(t *testing.T) {
	for _, change := range []string{"append", "draft", "empty", "message", "reload", "archive", "queued", "owner"} {
		t.Run(change, func(t *testing.T) {
			a, stopped := answering(t)
			original := a.Session.ID
			a.Prompt.Set("retained draft")
			confirmDraftFork(t, a, 0)
			if !*stopped || len(a.deferred) != 1 || a.Session.ID != original {
				t.Fatalf("edit did not wait for stop: %s", a.notice)
			}
			switch change {
			case "draft":
				a.Prompt.Set("new draft")
			case "empty":
				a.Prompt.Set("")
			case "message":
				a.Session.Messages[0].Content = "replacement"
			case "reload":
				a.resetPrompt(a.Prompt.String())
			case "archive":
				a.Session.Archives = append(a.Session.Archives, "compacted")
			case "queued":
				a.queued = []string{"new queued prompt"}
			case "owner":
				a.show(&conversation{Session: session.New(a.Config.Model)})
			}
			if change == "owner" {
				a.within(a.home, func() tea.Cmd { a.busy = false; return a.settleDeferred() })
				if a.home.Session.ID != original || a.Prompt.String() != "retained draft" {
					t.Fatal("hidden owner forked or replaced shared input")
				}
				return
			}
			draft := a.Prompt.String()
			if change == "queued" {
				draft = "new queued prompt\n\n" + draft
			}
			finish(a, "settled reply", context.Canceled)
			if change == "append" {
				if a.Session.ID == original || a.Prompt.String() != "look around" || a.busy {
					t.Fatalf("append-only stop prevented fork: %s", a.notice)
				}
			} else if a.Session.ID != original || a.Prompt.String() != draft {
				t.Fatalf("stale edit changed session/input: %s", a.notice)
			}
		})
	}
}

func TestSentPromptEditRejectsStalePreviewAndQueuedAdmission(t *testing.T) {
	a, stopped := answering(t)
	a.Prompt.Set("current draft")
	a.proposal = &proposal{Command: "id"}
	a.confirmFork(0)
	a.key(tea.KeyMsg{Type: tea.KeyEnter})
	if a.popup == nil || a.popup.Kind != "fork-draft-preview" {
		t.Fatal("draft preview missing")
	}
	a.Prompt.Set("newer input")
	a.key(key(":"))
	a.key(key("q"))
	a.key(tea.KeyMsg{Type: tea.KeyEnter})
	if a.popup != nil || *stopped || a.Prompt.String() != "newer input" {
		t.Fatal("unrelated proposal revived a stale fork menu")
	}
	a.confirmFork(0)
	request := a.popup.Fork
	a.popup = nil
	a.queued = []string{"waiting prompt"}
	a.forkPrompt(request, true)
	if *stopped || len(a.deferred) != 0 || len(a.queued) != 1 || a.Prompt.String() != "newer input" {
		t.Fatal("queued admission stopped work or lost unsent input")
	}
}

func TestSentPromptEditPreservesPendingStateWhenSaveFails(t *testing.T) {
	a := fixture(t)
	a.Session.Messages = []session.Message{{Role: "user", Content: "edit me"}}
	a.proposal, a.held, a.decision = &proposal{Command: "id"}, &question{label: "waiting"}, &draftDecision{recorded: true}
	proposal, held, decision := a.proposal, a.held, a.decision
	original, prompt := a.Session.ID, a.Prompt
	a.Store.Root = t.TempDir() + "/blocked"
	if err := os.WriteFile(a.Store.Root, []byte("file"), 0600); err != nil {
		t.Fatal(err)
	}
	confirmDraftFork(t, a, 0)
	if a.Session.ID != original || a.Prompt != prompt || a.proposal != proposal || a.held != held || a.decision != decision || strings.Contains(a.notice, "fork opened") {
		t.Fatal("failed save discarded current state")
	}
}

func TestSentPromptEditKeepsAgentsWithOriginalConversation(t *testing.T) {
	a := fixture(t)
	replies(a, func(string) string { return "child reply" })
	a.Session.Messages = []session.Message{{Role: "user", Content: "parent prompt"}}
	original := a.Session.ID
	child := begin(t, a, conversationSpec{Prompt: "child prompt", Label: "scout"})
	admitted(t, a, child)
	a.confirmFork(0)
	if a.popup != nil || !strings.Contains(a.notice, "agents to finish") {
		t.Fatal("fork allowed while child retained original owner")
	}
	a.watch(child.Session.ID)
	a.confirmFork(0)
	if a.popup != nil || child.Session.Parent != original || !strings.Contains(a.notice, "own conversation") {
		t.Fatal("watched child could change its identity")
	}
	a.watch("")
	ended(t, a, child)
	confirmDraftFork(t, a, 0)
	saved, err := a.Store.Load(original)
	if err != nil || len(saved.Agents) != 1 || saved.Agents[0].ID != child.Session.ID {
		t.Fatal("original lost child ownership")
	}
	branch, err := a.Store.Load(a.Session.ID)
	if err != nil || branch.ID == original || branch.Parent != "" || len(branch.Agents) != 0 {
		t.Fatal("new branch inherited original's agents")
	}
}
