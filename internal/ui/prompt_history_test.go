package ui

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/session"
)

func TestChildAdmissionSavesRootReferenceBeforeItsOwnWords(t *testing.T) {
	for _, test := range []struct {
		name                 string
		claimed, rootFailure bool
	}{{name: "root draft"}, {name: "claimed child draft", claimed: true}, {name: "root save failure", rootFailure: true}} {
		t.Run(test.name, func(t *testing.T) {
			a := fixture(t)
			seen := modelCalls(a, func(string) string { return "done" })
			root := a.conversation
			root.Session.Draft = "saved root draft"
			child := begin(t, a, conversationSpec{Prompt: "accepted child words", Label: "scout"})
			result := a.listen()()
			if err := a.Store.Save(child.Session); err != nil {
				t.Fatal(err)
			}
			a.Prompt.Set("newer unsent draft")
			wantDraft := a.Prompt.String()
			if test.claimed {
				a.promptClaim = &promptClaim{owner: child, buffer: a.Prompt}
				wantDraft = root.Session.Draft
			}
			a.runCommand("pin current root context")
			blocked := child.Session.ID
			if test.rootFailure {
				blocked = root.Session.ID
			}
			restore := blockDraftSave(t, a, blocked)
			a.Update(result)
			if test.rootFailure {
				restore()
			}
			wantReference := root.Session.ID
			if test.rootFailure {
				wantReference, wantDraft = "", "saved root draft"
			}
			saved, err := a.Store.Load(root.Session.ID)
			if err != nil || saved.FileHistory != wantReference || saved.Draft != wantDraft || !slices.Equal(saved.Pins, []string{"current root context"}) || child.admission == nil || !child.admission.failed || len(child.Session.Messages) != 0 || len(seen) != 0 {
				t.Fatalf("root/child save boundary lost ownership: %+v, %v, %s", saved, err, child.notice)
			}
			if strings.HasPrefix(child.notice, "file history preparation failed: ") != test.rootFailure {
				t.Fatalf("the notice names the wrong save: %s", child.notice)
			}
			a.Update(result)
			if a.historyWork != nil || len(seen) != 0 {
				t.Fatal("a second notification prepared the prompt again")
			}
			if !test.rootFailure {
				restore()
			}
			a.within(child, func() tea.Cmd { return a.runCommand("retry") })
			ended(t, a, child)
			history, err := a.Store.FileHistory(root.Session.ID)
			if err != nil || history.Next != 1 || len(history.Records) != 0 || child.Session.FileHistory != root.Session.ID || !slices.Equal(users(child.Session), []string{"accepted child words"}) || len(seen) != 1 || a.Prompt.String() != "newer unsent draft" {
				t.Fatalf("retry duplicated or lost the accepted work: %+v, %v", history, err)
			}
		})
	}
}

func TestMissingReferencedHistoryCannotBecomeFresh(t *testing.T) {
	for _, name := range []string{"live root", "saved root", "writer only"} {
		t.Run(name, func(t *testing.T) {
			a := fixture(t)
			seen := modelCalls(a, func(string) string { return "done" })
			root := a.Session.ID
			owner := a.conversation
			switch name {
			case "live root":
				a.Session.FileHistory = root
			case "saved root":
				stored := a.Session.Clone()
				stored.FileHistory = root
				if err := a.Store.Save(stored); err != nil {
					t.Fatal(err)
				}
			case "writer only":
				child := session.New(a.Session.Model)
				child.Parent, child.FileHistory, child.Directory = root, root, a.Directory
				if err := a.Store.Save(child); err != nil {
					t.Fatal(err)
				}
				owner = begin(t, a, conversationSpec{Resume: child.ID, Prompt: "keep accepted words"})
			}
			if owner == a.conversation {
				a.Prompt.Set("keep accepted words")
				a.submit()
			}
			a.Update(a.listen()())
			a.Update(tick(time.Now()))
			kept := owner.admission != nil && owner.admission.failed && len(owner.queued) == 1
			if name == "writer only" {
				kept = owner.ended && owner.Session.Draft == "keep accepted words"
			}
			if !kept || len(seen) != 0 || a.historyWork != nil {
				t.Fatal("missing authority admitted or lost accepted words")
			}
			if _, err := a.Store.FileHistory(root); !os.IsNotExist(err) {
				t.Fatalf("missing history was recreated: %v", err)
			}
		})
	}
}

// TestDormantRootReferenceRejectsInterveningSessionSave reads the root again that left the workspace, and refuses one
// that was saved while it was read.
func TestDormantRootReferenceRejectsInterveningSessionSave(t *testing.T) {
	a := fixture(t)
	seen := modelCalls(a, func(string) string { return "done" })
	root := a.Session.ID
	child := begin(t, a, conversationSpec{Prompt: "child words", Label: "scout"})
	result := a.listen()()
	a.sessionCommand("clear", "")
	a.Update(result)
	if child.admission == nil || child.admission.failed || a.historyWork == nil || a.historyWork.live || len(users(child.Session)) != 0 {
		t.Fatal("removed live root used a stale owner snapshot")
	}
	result = a.listen()()
	a.resume(root)
	a.runCommand("pin changed during dormant read")
	a.sessionCommand("clear", "")
	a.Update(result)
	if child.admission == nil || !child.admission.failed || len(seen) != 0 {
		t.Fatal("dormant snapshot survived resume, save and leave")
	}
	a.within(child, func() tea.Cmd { return a.runCommand("retry") })
	ended(t, a, child)
	saved, err := a.Store.Load(root)
	if err != nil || saved.FileHistory != root || !slices.Equal(saved.Pins, []string{"changed during dormant read"}) || len(seen) != 1 || a.Session.FileHistory != "" {
		t.Fatalf("fresh dormant retry lost context or changed another root: %+v, %v", saved, err)
	}
}

// TestARootSavedWhileItIsReadIsReadAgain lets two agents start at once, where one saves the root the other reads.
func TestARootSavedWhileItIsReadIsReadAgain(t *testing.T) {
	a := fixture(t)
	root := session.New("test-model")
	root.Messages = []session.Message{{Role: "user", Content: strings.Repeat("words ", 20000)}}
	if err := a.Store.Save(root); err != nil {
		t.Fatal(err)
	}
	saved := make(chan error, 1)
	go func() {
		var err error
		for range 40 {
			err = errors.Join(err, a.Store.Save(root))
			time.Sleep(5 * time.Millisecond)
		}
		saved <- err
	}()
	for {
		if got, info, err := readRoot(t.Context(), a.Store, root.ID); err != nil || got.ID != root.ID || info == nil {
			t.Fatalf("got %s, %v", got.ID, err)
		}
		select {
		case err := <-saved:
			if err != nil {
				t.Fatal(err)
			}
			return
		default:
		}
	}
}

// TestAPromptReadsTheFileHistoryAgainThatChangedMeanwhile lets the conversation on screen get its first file history
// while the prompt of its agent waits for it.
func TestAPromptReadsTheFileHistoryAgainThatChangedMeanwhile(t *testing.T) {
	a := fixture(t)
	replies(a, func(string) string { return "done" })
	c := begin(t, a, conversationSpec{Prompt: "look"})
	first := a.historyWork
	if first == nil || first.owner != c || first.required {
		t.Fatalf("the agent reads no new file history: %+v", first)
	}
	a.Session.FileHistory = a.Session.ID
	history := session.FileHistory{Version: 1, Root: a.Session.ID, Low: 1, Next: 1}
	if err := errors.Join(a.Store.SaveFileHistory(history), a.Store.Save(a.Session)); err != nil {
		t.Fatal(err)
	}

	report := ended(t, a, c)
	if report.Reason != "replied" || !slices.Equal(users(c.Session), []string{"look"}) || c.Session.FileHistory != a.Session.ID {
		t.Fatalf("the agent did not start: %+v", report)
	}
}

func TestPromptHistoryInitializationMustSaveBeforeAdmission(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permission failure requires an unprivileged user")
	}
	for _, existing := range []bool{false, true} {
		t.Run(map[bool]string{false: "fresh", true: "unreferenced existing"}[existing], func(t *testing.T) {
			a := fixture(t)
			seen := modelCalls(a, func(string) string { return "done" })
			blocked, boundary := a.Store.Root, uint64(1)
			if existing {
				boundary = 7
				if err := a.Store.SaveFileHistory(session.FileHistory{Version: 1, Root: a.Session.ID, Low: boundary, Next: boundary}); err != nil {
					t.Fatal(err)
				}
				blocked = filepath.Join(a.Store.Root, "file-history")
			}
			if err := os.MkdirAll(blocked, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(blocked, 0500); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(blocked, 0700) })
			a.Prompt.Set("accepted once")
			a.Update(a.submit()())
			if a.admission == nil || !a.admission.failed || a.Session.FileHistory != "" || len(seen) != 0 {
				t.Fatal("failed private initialization admitted words")
			}
			history, err := a.Store.FileHistory(a.Session.ID)
			if existing && (err != nil || history.Next != boundary) || !existing && !os.IsNotExist(err) {
				t.Fatalf("failed initialization changed history: %+v, %v", history, err)
			}
			if err := os.Chmod(blocked, 0700); err != nil {
				t.Fatal(err)
			}
			a.runCommand("retry")
			drain(t, a)
			if a.Session.FileHistory != a.Session.ID || !slices.Equal(users(a.Session), []string{"accepted once"}) || a.Session.Messages[0].Checkpoint.Boundary != boundary || len(seen) != 1 {
				t.Fatal("explicit initialization retry lost or duplicated the prompt/history")
			}
		})
	}
}

func TestCompactionKeepsCurrentReferenceAndArchiveRestoreStartsNewRoot(t *testing.T) {
	a := fixture(t)
	candidate := a.Session.Clone()
	a.Session.FileHistory = a.Session.ID
	a.finishCompact(compactMsg{Session: candidate})
	savedRoot, err := a.Store.Load(a.Session.ID)
	if err != nil || savedRoot.FileHistory != a.Session.ID || a.Session.FileHistory != a.Session.ID {
		t.Fatal("older compaction result erased the current history reference")
	}

	child := a.Session.Clone()
	child.Parent, child.ID, child.Label = a.Session.ID, session.ID(), "child"
	child.Children = []session.Child{{ID: session.ID(), Name: "old descendant"}}
	archive, err := a.Store.Archive(child)
	if err != nil {
		t.Fatal(err)
	}
	a.restore(archive)
	saved, err := a.Store.Load(a.Session.ID)
	if err != nil || saved.ID == child.ID || saved.Parent != "" || saved.Label != "" || saved.FileHistory != "" || len(saved.Children) != 0 {
		t.Fatalf("restored archive retained old root authority: %+v, %v", saved, err)
	}
	if strings.Contains(Export(child), "file_history") {
		t.Fatal("private root reference reached transcript export")
	}
}
