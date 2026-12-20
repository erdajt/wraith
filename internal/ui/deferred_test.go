package ui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/editor"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/session"
)

// answering puts a conversation in the middle of a reply and reports whether that reply was told to stop.
func answering(t *testing.T) (*App, *bool) {
	t.Helper()
	a := fixture(t)
	a.focus = "chat"
	a.Session.Messages = []session.Message{{Role: "user", Content: "look around"}}
	stopped := false
	a.generation, a.agentStopped = session.ID(), false
	a.busy, a.cancel = true, func() { stopped = true }
	a.partial = session.Message{Role: "assistant", Content: "looking"}
	return a, &stopped
}

// finish delivers the end of the reply a conversation was in the middle of.
func finish(a *App, content string, err error) {
	a.Update(streamMsg{Serial: a.streamSerial, Final: true, Err: err, Chunk: ollama.Response{Done: true, Message: session.Message{Role: "assistant", Content: content}}})
}

// TestCommandsAreTakenWhileTheAssistantAnswers runs what only concerns the user at once, and takes a change to
// what the model is or reads to apply it when the reply is finished.
func TestCommandsAreTakenWhileTheAssistantAnswers(t *testing.T) {
	a, stopped := answering(t)
	shows := a.showThinking
	a.runCommand("theme nord")
	a.runCommand(fmt.Sprintf("set appearance.thinking %t", !shows))
	if a.Config.Theme != "nord" || a.showThinking == shows || len(a.deferred) != 0 {
		t.Fatalf("a command that only concerns the user waited: %q", a.notice)
	}

	temperature, limit := a.Config.Temperature, a.Config.ReplyLimit
	a.runCommand("set temperature 0.3")
	a.runCommand("set reply_limit 512")
	a.runCommand("set temperature 0.4")
	if a.Config.Temperature != temperature || a.Config.ReplyLimit != limit || len(a.deferred) != 2 || !strings.Contains(a.notice, "applies when this response is finished") {
		t.Fatalf("a model setting changed under the reply being written, or was refused: %q", a.notice)
	}
	if text := shown(a); !strings.Contains(text, "◇ after this response · temperature = 0.4") || !strings.Contains(text, "◇ after this response · reply_limit = 512") || strings.Contains(text, "0.3") {
		t.Fatalf("what waits for the reply is not listed:\n%s", text)
	}
	a.runCommand("compact")
	if len(a.deferred) != 3 || a.compacting || *stopped {
		t.Fatalf("a compaction did not wait for the reply: %q", a.notice)
	}

	a.deferred = a.deferred[:2]
	finish(a, "nothing here.", nil)
	if a.Config.Temperature != 0.4 || a.Config.ReplyLimit != 512 || len(a.deferred) != 0 {
		t.Fatalf("the settings were not applied when the reply finished: %v %d, %d waiting", a.Config.Temperature, a.Config.ReplyLimit, len(a.deferred))
	}
	if last := a.Session.Messages[len(a.Session.Messages)-1]; last.Content != "nothing here." || last.Interrupted || *stopped {
		t.Fatalf("the reply did not finish undisturbed: %+v", last)
	}
}

// TestModelChangedDuringAReplyIsUsedForTheRestOfTheTurn switches the model once the reply is finished, and lets a
// turn that goes on wait for the new model instead of ending.
func TestModelChangedDuringAReplyIsUsedForTheRestOfTheTurn(t *testing.T) {
	a, _ := answering(t)
	seen := modelCalls(a, func(string) string { return "done" })
	before := a.Session.Model
	a.runCommand("model another-model")
	if a.Session.Model != before || a.Config.Model == "another-model" || a.loading {
		t.Fatalf("the model changed under the reply being written: %q", a.notice)
	}
	finish(a, "first part.", nil)
	if a.Session.Model != "another-model" || a.Config.Model != "another-model" || !a.loading {
		t.Fatalf("the model was not changed when the reply finished: %s, loading %v: %q", a.Session.Model, a.loading, a.notice)
	}

	if cmd := a.startChat(); cmd != nil || a.busy || a.modelWait == "" {
		t.Fatalf("a turn did not wait for the model: %q", a.notice)
	}
	a.Update(infoMsg{Serial: a.loadSerial, Model: "another-model"})
	if !a.busy || a.modelWait != "" || a.loading {
		t.Fatalf("the turn did not go on once the model was loaded: %q", a.notice)
	}
	select {
	case <-seen:
	case <-t.Context().Done():
		t.Fatal("no request was made to the new model")
	}
}

// TestCommandThatReplacesTheConversationStopsTheReplyFirst stops the answer under way, the way /cancel does, and
// runs the command as soon as the stop has taken effect.
func TestCommandThatReplacesTheConversationStopsTheReplyFirst(t *testing.T) {
	a, stopped := answering(t)
	before := a.Session.ID
	a.runCommand("clear")
	if !*stopped || a.Session.ID != before || len(a.deferred) != 1 || !strings.Contains(a.notice, "stopping the response") {
		t.Fatalf("the reply was not stopped first: stopped %v: %q", *stopped, a.notice)
	}
	finish(a, "", context.Canceled)
	if a.Session.ID == before || len(a.Session.Messages) != 0 || len(a.deferred) != 0 || a.busy {
		t.Fatalf("the new chat did not open once the reply had stopped: %q", a.notice)
	}
	saved, err := a.Store.Load(before)
	if err != nil || len(saved.Messages) != 2 || !saved.Messages[1].Interrupted {
		t.Fatalf("what the stopped reply had written was not kept: %+v %v", saved.Messages, err)
	}
}

// TestPrivateValueSetDuringAReplyAppliesAfterIt keeps the values a reply was asked for with until it is finished.
func TestPrivateValueSetDuringAReplyAppliesAfterIt(t *testing.T) {
	a, _ := answering(t)
	a.Prompt.Set("TARGET=first.example")
	a.submit()
	if a.Variables.Redact("first.example") != "first.example" || len(a.deferred) != 1 || strings.Contains(a.notice, "first.example") || strings.Contains(shown(a), "first.example") {
		t.Fatalf("a private value changed under the reply, or was shown: %q", a.notice)
	}
	finish(a, "done.", nil)
	if a.Variables.Redact("first.example") != "wraith::TARGET" || len(a.deferred) != 0 {
		t.Fatalf("the private value was not set when the reply finished: %q", a.notice)
	}
}

// TestModeThatChangesTheRequestFormatWaitsAndApprovalModesDoNot changes who approves at once, and waits with a
// mode under which the assistant asks differently.
func TestModeThatChangesTheRequestFormatWaitsAndApprovalModesDoNot(t *testing.T) {
	a, _ := answering(t)
	a.Config.Execution.Mode = "manual"
	a.runCommand("mode dangerous")
	if a.mode() != "dangerous" || len(a.deferred) != 0 {
		t.Fatalf("a change of who approves waited: %q", a.notice)
	}
	a.runCommand("mode blocks")
	if a.mode() != "dangerous" || len(a.deferred) != 1 {
		t.Fatalf("the request format changed under the reply being written: %q", a.notice)
	}
	finish(a, "done.", nil)
	if a.mode() != "blocks" || len(a.deferred) != 0 {
		t.Fatalf("the mode was not changed when the reply finished: %s: %q", a.mode(), a.notice)
	}
}

// TestModelPickedFromTheListDuringAReplyIsTakenForTheNextRequest opens the picker over a reply being written
// and takes the choice for when the reply is finished.
func TestModelPickedFromTheListDuringAReplyIsTakenForTheNextRequest(t *testing.T) {
	a, stopped := answering(t)
	before := a.Session.Model
	a.popup = &menu{Kind: "models-loading"}
	a.Update(modelsMsg{Serial: a.catalogSerial, Models: []ollama.Model{{Name: "another-model"}}})
	if a.popup == nil || a.popup.Kind != "models" {
		t.Fatalf("the model list did not open over a reply: %q", a.notice)
	}
	a.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if a.Session.Model != before || len(a.deferred) != 1 || *stopped {
		t.Fatalf("the choice was not taken for later: %s: %q", a.Session.Model, a.notice)
	}
	finish(a, "done.", nil)
	if a.Session.Model != "another-model" {
		t.Fatalf("the chosen model was not used once the reply finished: %q", a.notice)
	}
}

// TestCompactionAskedForDuringAReplyStartsAfterIt keeps a compaction from running ahead of the reply it waits
// for, and starts it once the reply is stored.
func TestCompactionAskedForDuringAReplyStartsAfterIt(t *testing.T) {
	a, stopped := answering(t)
	modelCalls(a, func(string) string { return "summary" })
	a.runCommand("compact")
	if a.compacting || *stopped || len(a.deferred) != 1 {
		t.Fatalf("the compaction did not wait: %q", a.notice)
	}
	finish(a, "nothing here.", nil)
	if !a.compacting || len(a.deferred) != 0 {
		t.Fatalf("the compaction did not start once the reply was finished: %q", a.notice)
	}
	if last := a.Session.Messages[len(a.Session.Messages)-1]; last.Content != "nothing here." {
		t.Fatalf("the reply was not stored before the compaction: %+v", last)
	}
}

// TestTheUsersOwnBlockAndTheEditorWaitForTheReply takes a block the user runs and the editor they ask for while a
// reply is written, and starts both once the reply is finished.
func TestTheUsersOwnBlockAndTheEditorWaitForTheReply(t *testing.T) {
	a, stopped := answering(t)
	a.selectedBlock = editor.Block{Language: "sh", Text: "printf ready"}
	a.blockAction("run")
	a.edit("prompt", "", "", -1)
	if a.proposal != nil || a.editing || len(a.deferred) != 2 || len(a.jobs.Snapshot()) != 0 || *stopped {
		t.Fatalf("the block or the editor did not wait for the reply: %q", a.notice)
	}
	if text := shown(a); !strings.Contains(text, "◇ after this response · your block") || !strings.Contains(text, "◇ after this response · the editor") {
		t.Fatalf("what waits for the reply is not listed:\n%s", text)
	}

	finish(a, "nothing to run.", nil)
	jobs := a.jobs.Snapshot()
	if len(jobs) != 1 || !strings.Contains(jobs[0].Record.Command, "printf ready") || !a.editing || len(a.deferred) != 0 {
		t.Fatalf("the block and the editor did not follow the reply: %d jobs, editing %v, %d waiting: %q", len(jobs), a.editing, len(a.deferred), a.notice)
	}
}

func TestConversationReplacementDiscardsQueuedEditor(t *testing.T) {
	for _, same := range []bool{true, false} {
		for _, editorFirst := range []bool{true, false} {
			t.Run(fmt.Sprintf("same=%t/editor-first=%t", same, editorFirst), func(t *testing.T) {
				a, stopped := answering(t)
				a.Config.Editor = []string{"sh", "-c", "exit 0"}
				saved := a.Session.Clone()
				saved.Directory = a.Directory
				if !same {
					saved.ID = session.ID()
				}
				if err := a.Store.Save(saved); err != nil {
					t.Fatal(err)
				}
				if editorFirst {
					a.edit("output", "", "old output", -1)
				}
				a.runCommand("resume " + saved.ID)
				if !editorFirst {
					a.edit("output", "", "old output", -1)
				}
				finish(a, "", context.Canceled)
				files, err := filepath.Glob(filepath.Join(a.Paths.Cache, "edits", "*"))
				if err != nil || len(files) != 0 || a.editing || a.editorFile != nil || len(a.deferred) != 0 || !*stopped || a.Session.ID != saved.ID {
					t.Fatalf("replacement launched stale editor: %s; files %v, %v", a.notice, files, err)
				}
			})
		}
	}
}

func TestIdleReplacementDiscardsHeldEditorOnlyWhenAccepted(t *testing.T) {
	a, _ := answering(t)
	a.Config.Editor = []string{"sh", "-c", "exit 0"}
	a.Session.Directory = a.Directory
	a.edit("output", "", "old output", -1)
	a.popup = &menu{Kind: "help"}
	finish(a, "done", nil)
	if a.busy || a.editing || len(a.deferred) != 1 {
		t.Fatal("editor did not wait behind the open dialog")
	}
	a.confirmFork(-1)
	if len(a.deferred) != 1 {
		t.Fatal("refused fork discarded the editor")
	}
	other := false
	a.afterTurn("other", "other work", func() tea.Cmd { other = true; return nil })
	id := a.Session.ID
	a.resume(id)
	a.popup = nil
	a.settleDeferred()
	files, err := filepath.Glob(filepath.Join(a.Paths.Cache, "edits", "*"))
	if err != nil || len(files) != 0 || a.Session.ID != id || a.editing || a.editorFile != nil || !other || len(a.deferred) != 0 {
		t.Fatalf("idle resume lost unrelated work or launched stale editor: %s", a.notice)
	}
}

func TestAssistantCancellationKeepsQueuedEditor(t *testing.T) {
	a, stopped := answering(t)
	a.Config.Editor = []string{"sh", "-c", "exit 0"}
	a.edit("output", "", "the requested output", -1)
	a.queued = []string{"unsent words"}
	a.runCommand("clear")
	if *stopped || len(a.deferred) != 1 {
		t.Fatal("refused replacement stopped the reply or discarded the editor")
	}
	a.runCommand("cancel")
	finish(a, "", context.Canceled)
	if !*stopped || !a.editing || a.editorFile == nil || len(a.deferred) != 0 || a.Prompt.String() != "unsent words" {
		t.Fatalf("assistant cancellation lost user intent: %s", a.notice)
	}
	f := a.editorFile
	if data, err := os.ReadFile(f.Path); err != nil || string(data) != "the requested output" {
		t.Fatalf("queued editor opened wrong text: %q, %v", data, err)
	}
	a.Update(editedMsg{owner: a.conversation, Kind: "output", File: f})
	if a.editing {
		t.Fatal("editor did not return")
	}
}

func TestDeferredReplacementKeepsNewInput(t *testing.T) {
	for _, submit := range []bool{false, true} {
		for _, text := range []string{"original draft", "new instructions"} {
			t.Run(fmt.Sprintf("submit=%t/text=%s", submit, text), func(t *testing.T) {
				a, stopped := answering(t)
				id := a.Session.ID
				a.Prompt.Set("original draft")
				a.runCommand("clear")
				a.Prompt.Set(text)
				if submit {
					a.submit()
				}
				finish(a, "", context.Canceled)
				if !submit && text == "original draft" {
					if a.Session.ID == id || a.Prompt.String() != "" {
						t.Fatal("unchanged input prevented authorized replacement")
					}
					return
				}
				if !*stopped || a.Session.ID != id || a.Prompt.String() != text || len(a.queued) != 0 || len(a.deferred) != 0 || a.busy {
					t.Fatalf("replacement lost newer input: draft %q, queue %v, notice %s", a.Prompt.String(), a.queued, a.notice)
				}
				saved, err := a.Store.Load(id)
				if err != nil || len(saved.Messages) != 2 || !saved.Messages[1].Interrupted {
					t.Fatalf("cancelled reply not saved: %+v, %v", saved.Messages, err)
				}
			})
		}
	}
}

func TestDeferredReplacementAfterWatchKeepsShownDraft(t *testing.T) {
	for _, submit := range []bool{false, true} {
		t.Run(fmt.Sprintf("submit=%t", submit), func(t *testing.T) {
			a := fixture(t)
			replies(a, func(string) string { return "agent reply" })
			owner := a.conversation
			id := owner.Session.ID
			c := begin(t, a, conversationSpec{Prompt: "look", Label: "scout"})
			ended(t, a, c)
			a.busy, a.partial = true, session.Message{Role: "assistant", Content: "unfinished"}
			a.Prompt.Set("same words")
			a.runCommand("clear")
			if submit {
				a.submit()
			}
			a.watch(c.Session.ID)
			shown := a.shown
			a.Prompt.Set("same words")
			a.Update(streamMsg{owner: owner, Serial: owner.streamSerial, Final: true, Err: context.Canceled})
			if a.shown != shown || a.conversation != shown || a.home != owner || a.Prompt.String() != "same words" || len(owner.deferred) != 0 || owner.busy {
				t.Fatalf("offscreen replacement changed shown conversation: %s", a.notice)
			}
			if submit && (!owner.queuedDraft || len(owner.queued) != 1 || owner.queued[0] != "same words") {
				t.Fatalf("offscreen submitted input lost: %v", owner.queued)
			}
			if !submit && !strings.Contains(owner.notice, "return to this conversation") {
				t.Fatalf("offscreen replacement refusal missing: %s", owner.notice)
			}
			a.within(owner, func() tea.Cmd { a.restoreQueued(); return nil })
			a.Update(tick(time.Now()))
			if owner.busy || owner.Session.ID != id || len(owner.Session.Messages) != 1 || a.shown != shown || a.Prompt.String() != "same words" {
				t.Fatal("offscreen cancelled queue restarted or changed shown input")
			}
			a.Prompt.Set("newer shown draft")
			a.watch("")
			want := "newer shown draft"
			if submit {
				want = "same words\n\n" + want
			}
			a.Update(tick(time.Now()))
			if a.shown != owner || owner.busy || owner.Session.ID != id || owner.queuedDraft || len(owner.queued) != 0 || a.Prompt.String() != want || len(owner.Session.Messages) != 1 || !owner.Session.Messages[0].Interrupted {
				t.Fatalf("replacement remained active after return: %s", a.notice)
			}
		})
	}
}

func TestDeferredSharingDoesNotSendHeldDraft(t *testing.T) {
	a := fixture(t)
	replies(a, func(string) string { return "agent reply" })
	owner := a.conversation
	c := begin(t, a, conversationSpec{Prompt: "look", Label: "scout"})
	ended(t, a, c)
	a.Config.Execution.Mode = "blocks"
	a.approve(proposal{Command: "printf retained-evidence"})
	a.runApproved()
	drain(t, a)
	r := a.activeRun
	if r.Finished.IsZero() || len(a.Session.Messages) != 0 {
		t.Fatal("private command did not finish without sharing")
	}
	a.popup = nil
	a.busy, a.partial = true, session.Message{Role: "assistant", Content: "unfinished"}
	a.runCommand("clear")
	a.shareRun(r)
	a.Prompt.Set("review these words")
	a.submit()
	a.watch(c.Session.ID)
	a.Prompt.Set("shown draft")
	a.Update(streamMsg{owner: owner, Serial: owner.streamSerial, Final: true, Err: context.Canceled})
	a.Update(tick(time.Now()))
	if owner.busy || !owner.queuedDraft || len(owner.queued) != 1 || owner.queued[0] != "review these words" || a.Prompt.String() != "shown draft" || owner.receiptSession != "" {
		t.Fatal("deferred sharing consumed or restarted held input")
	}
	pump(t, a, "deferred share inspection", func() bool { return a.historyWork == nil })
	saved, err := a.Store.Load(owner.Session.ID)
	if err != nil || len(saved.Messages) != 2 || !saved.Messages[0].Interrupted || !strings.Contains(saved.Messages[1].Content, "retained-evidence") || len(saved.SharedRuns) != 1 {
		t.Fatalf("explicit sharing lost evidence: %+v, %v", saved, err)
	}
	a.watch("")
	if a.Prompt.String() != "review these words\n\nshown draft" || owner.queuedDraft {
		t.Fatal("shared evidence prevented draft recovery")
	}
}
