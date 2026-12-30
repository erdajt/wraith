package ui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestSavedChildDraftFollowsExplicitWatchAndSubmission(t *testing.T) {
	a := fixture(t)
	seen := replies(a, func(string) string { return "done" })
	c := begin(t, a, conversationSpec{Prompt: "first", Label: "scout"})
	ended(t, a, c)
	c.Session.Draft = "saved child input"
	if err := a.Store.Save(c.Session); err != nil {
		t.Fatal(err)
	}

	a.Prompt.Set("unrelated input")
	a.watch(c.Session.ID)
	if a.Prompt.String() != "unrelated input" || !strings.Contains(a.notice, "saved input retained") || len(*seen) != 1 {
		t.Fatal("watch replaced current input or sent the saved draft")
	}
	a.submit()
	woken := a.shown
	pump(t, a, "unrelated reply", func() bool { return woken.ended })
	saved, err := a.Store.Load(c.Session.ID)
	if err != nil || saved.Draft != "saved child input" {
		t.Fatalf("an unrelated prompt consumed the saved draft: %q, %v", saved.Draft, err)
	}

	a.watch("")
	a.watch(c.Session.ID)
	if a.Prompt.String() != saved.Draft || len(*seen) != 2 {
		t.Fatal("explicit watch did not recover unsent input")
	}
	owner := a.shown
	a.Prompt.Set("edited recovered input")
	a.watch("")
	if _, _, err := a.startConversation(conversationSpec{Resume: c.Session.ID, Prompt: "separate task"}, nil); err == nil || !strings.Contains(err.Error(), "unsent input") {
		t.Fatal("resuming another owner bypassed its recovered draft")
	}
	a.watch(c.Session.ID)
	if a.shown != owner || a.Prompt.String() != "edited recovered input" {
		t.Fatal("watch-away lost the recovered input's owner")
	}
	a.submit()
	woken = a.shown
	a.watch("")
	pump(t, a, "edited reply", func() bool { return woken.ended })
	saved, err = a.Store.Load(c.Session.ID)
	if err != nil || saved.Draft != "" || !slices.Equal(users(saved), []string{"first", "unrelated input", "edited recovered input"}) || len(*seen) != 3 {
		t.Fatalf("recovered submission was lost or retained twice: %+v, %v", saved, err)
	}
}

func TestQuitSavesChildQueuesOnceAcrossPartialFailures(t *testing.T) {
	a := fixture(t)
	queued := make(chan struct{})
	replies(a, func(string) string {
		<-queued
		return "done"
	})
	children := []*conversation{
		begin(t, a, conversationSpec{Prompt: "first", Label: "first"}),
		begin(t, a, conversationSpec{Prompt: "second", Label: "second"}),
	}
	slices.SortFunc(children, func(a, b *conversation) int { return strings.Compare(a.Session.ID, b.Session.ID) })
	for _, c := range children {
		admitted(t, a, c)
		if _, err := a.sendConversation(c, "unsent "+c.label, false); err != nil {
			t.Fatal(err)
		}
	}
	close(queued)

	a.Prompt.Set("root draft")
	a.width, a.height = 120, 40
	a.windowAction("v")
	a.Prompt.Set("")
	a.runCommand("q")
	if children[0].queuedDraft || children[1].queuedDraft || len(a.windows) != 1 {
		t.Fatal("closing a split held the child queues")
	}
	a.Prompt.Set("root draft")
	if cmd := a.quit(); cmd != nil || children[0].queuedDraft || children[1].queuedDraft || len(children[0].queued) != 1 || len(children[1].queued) != 1 {
		t.Fatal("a refused quit discarded or held child input")
	}

	restoreChild := blockDraftSave(t, a, children[1].Session.ID)
	if cmd := a.closeWorkspace(closeRequest{All: true, Save: true}); cmd != nil {
		t.Fatal("partial failed save quit the workspace")
	}
	if children[1].queuedDraft {
		t.Fatal("a failed quit held the input that was not saved")
	}
	first, err := a.Store.Load(children[0].Session.ID)
	if err != nil || first.Draft != "unsent "+children[0].label || len(children[0].queued) != 0 || len(children[1].queued) != 1 {
		t.Fatalf("partial save did not publish each owner separately: %q, %v", first.Draft, err)
	}
	a.closeWorkspace(closeRequest{All: true, Save: true})
	if children[0].Session.Draft != first.Draft || a.Prompt.String() != "root draft" {
		t.Fatal("repeated failed quit duplicated child input or cleared the root draft")
	}
	restoreChild()
	restoreRoot := blockDraftSave(t, a, a.Session.ID)
	a.closeWorkspace(closeRequest{All: true, Save: true})
	if len(children[1].queued) != 0 || a.Prompt.String() != "root draft" {
		t.Fatal("root save failure lost the separately saved child transition")
	}
	restoreRoot()
	if cmd := a.closeWorkspace(closeRequest{All: true, Save: true}); cmd == nil {
		t.Fatalf("saved quit failed: %s", a.notice)
	}
	for _, c := range children {
		saved, err := a.Store.Load(c.Session.ID)
		if err != nil || saved.Draft != "unsent "+c.label {
			t.Fatalf("saved child input duplicated: %q, %v", saved.Draft, err)
		}
	}
}

// TestAQuitThatIsRefusedLeavesQueuedPromptsToBeSent keeps the user's conversation and its agents at work.
func TestAQuitThatIsRefusedLeavesQueuedPromptsToBeSent(t *testing.T) {
	a := fixture(t)
	replies(a, func(string) string { return "done" })
	h := &preparing{}
	a.begin = h.hook
	c := begin(t, a, conversationSpec{Prompt: "look"})
	if cmd := a.quit(); cmd != nil || h.ctx.Err() != nil || !strings.Contains(a.notice, "unsent draft for") {
		t.Fatalf("quit with an unsent prompt: %q, %v", a.notice, h.ctx.Err())
	}
	h.settle(nil, nil)
	if report := ended(t, a, c); report.Reason != "replied" || !slices.Equal(users(c.Session), []string{"look"}) {
		t.Fatalf("%+v", report)
	}
}

func TestStoppedChildKeepsInputWhenItsSaveFails(t *testing.T) {
	a := fixture(t)
	seen := replies(a, func(string) string { return "done" })
	c := begin(t, a, conversationSpec{Prompt: "first", Label: "scout"})
	admitted(t, a, c)
	if _, err := a.sendConversation(c, "still unsent", false); err != nil {
		t.Fatal(err)
	}
	restore := blockDraftSave(t, a, c.Session.ID)
	a.stopConversation(c, "stopped by the user")
	pump(t, a, "stopped response", func() bool { return !c.busy })
	if c.ended || a.background[c.Session.ID] != c || len(c.queued) != 1 || !c.queuedDraft {
		t.Fatal("failed stop save discarded the child or its words")
	}
	restore()
	a.Prompt.Set("root unsent input")
	a.watch(c.Session.ID)
	if a.Prompt.String() != "root unsent input" || len(c.queued) != 1 || a.claimedPrompt() != nil {
		t.Fatal("watch mixed the stopped child's queue with unrelated input")
	}
	a.Prompt.Set("")
	a.watch(c.Session.ID)
	if a.Prompt.String() != "still unsent" || a.claimedPrompt() == nil {
		t.Fatal("watch did not recover the stopped child's input")
	}
	a.Prompt.Set("edited before exit")
	a.watch("")
	pump(t, a, "child rest", func() bool { return c.ended })
	if cmd := a.closeWorkspace(closeRequest{All: true, Save: true}); cmd == nil {
		t.Fatalf("saved exit failed: %s", a.notice)
	}
	saved, err := a.Store.Load(c.Session.ID)
	root, rootErr := a.Store.Load(a.Session.ID)
	if err != nil || rootErr != nil || saved.Draft != "edited before exit" || root.Draft != "" || len(*seen) > 1 {
		t.Fatalf("watch-away saved child input under the wrong owner: %q, %q, %v, %v", saved.Draft, root.Draft, err, rootErr)
	}
}

// TestAFailedSaveOnQuitKeepsBackTheWordsOfAStoppedAgent leaves words that were held before the quit unsent.
func TestAFailedSaveOnQuitKeepsBackTheWordsOfAStoppedAgent(t *testing.T) {
	a := fixture(t)
	seen := replies(a, func(string) string { return "done" })
	c := begin(t, a, conversationSpec{Prompt: "first", Label: "scout"})
	admitted(t, a, c)
	if _, err := a.sendConversation(c, "still unsent", false); err != nil {
		t.Fatal(err)
	}
	restore := blockDraftSave(t, a, c.Session.ID)
	a.stopConversation(c, "stopped by the user")
	if cmd := a.closeWorkspace(closeRequest{All: true, Save: true}); cmd != nil || !strings.Contains(a.notice, "save failed") || !c.queuedDraft {
		t.Fatalf("the failed quit released the words of a stopped agent: %q", a.notice)
	}

	restore()
	c.owedAfter = time.Time{}
	ended(t, a, c)
	saved, err := a.Store.Load(c.Session.ID)
	if err != nil || saved.Draft != "still unsent" || len(*seen) > 1 {
		t.Fatalf("the words did not become the draft: %q, %d requests, %v", saved.Draft, len(*seen), err)
	}
}

func TestRecoveredChildInputKeepsRootQueueSeparateOnQuit(t *testing.T) {
	for _, cleared := range []bool{false, true} {
		t.Run(map[bool]string{false: "retained child input", true: "cleared child input"}[cleared], func(t *testing.T) {
			a := fixture(t)
			replies(a, func(string) string { return "done" })
			c := begin(t, a, conversationSpec{Prompt: "first", Label: "scout"})
			ended(t, a, c)
			c.Session.Draft = "child input"
			if err := a.Store.Save(c.Session); err != nil {
				t.Fatal(err)
			}
			root := a.conversation
			var answered []string
			a.raise(posed(a, "request", &answered))
			if _, err := a.sendConversation(root, "root queue", false); err != nil {
				t.Fatal(err)
			}
			a.watch(c.Session.ID)
			root.queuedDraft = true
			if cleared {
				a.Prompt.Set("")
			}
			a.watch("")
			if cleared {
				if a.Prompt.String() != "root queue" || len(root.queued) != 0 || a.claimedPrompt() != nil {
					t.Fatal("an empty child claim took ownership of restored root input")
				}
			} else if a.Prompt.String() != "child input" || !slices.Equal(root.queued, []string{"root queue"}) {
				t.Fatal("watch root moved its queue into the child's recovered input")
			}
			if cmd := a.closeWorkspace(closeRequest{All: true, Save: true}); cmd == nil {
				t.Fatalf("saved quit failed: %s", a.notice)
			}
			child, childErr := a.Store.Load(c.Session.ID)
			saved, err := a.Store.Load(root.Session.ID)
			if childErr != nil || err != nil || child.Draft != "child input" || saved.Draft != "root queue" {
				t.Fatalf("quit mixed owners: %q, %q, %v, %v", child.Draft, saved.Draft, childErr, err)
			}
		})
	}
}

func TestQueuedRecoveryConsumesOnlyItsSavedBaseline(t *testing.T) {
	for _, changed := range []bool{false, true} {
		t.Run(map[bool]string{false: "unchanged", true: "newer saved input"}[changed], func(t *testing.T) {
			a := fixture(t)
			replies(a, func(string) string { return "done" })
			c := begin(t, a, conversationSpec{Prompt: "first", Label: "scout"})
			admitted(t, a, c)
			c.Session.Draft = "saved child input"
			if err := a.Store.Save(c.Session); err != nil {
				t.Fatal(err)
			}
			a.watch(c.Session.ID)
			a.Prompt.Set("edited recovered input")
			a.submit()
			a.watch(c.Session.ID)
			if a.Prompt.String() != "" || !slices.Equal(c.queued, []string{"edited recovered input"}) {
				t.Fatal("watch offered an already queued saved draft again")
			}

			want := ""
			if changed {
				want = "newer independently saved input"
				c.Session.Draft = want
				if err := a.Store.Save(c.Session); err != nil {
					t.Fatal(err)
				}
			}
			a.Prompt.Set("newer shared draft")
			a.watch("")
			ended(t, a, c)
			saved, err := a.Store.Load(c.Session.ID)
			if err != nil || saved.Draft != want || !slices.Equal(users(saved), []string{"first", "edited recovered input"}) || a.Prompt.String() != "newer shared draft" {
				t.Fatalf("queued recovery consumed newer input: %q, %v", saved.Draft, err)
			}
		})
	}
}

func blockDraftSave(t *testing.T, a *App, id string) func() {
	t.Helper()
	path := filepath.Join(a.Store.Root, "sessions", id+".json.gz")
	if err := os.Rename(path, path+".held"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	return func() {
		t.Helper()
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(path+".held", path); err != nil {
			t.Fatal(err)
		}
	}
}
