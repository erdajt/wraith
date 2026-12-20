package ui

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/erdajt/wraith/internal/provider"
	"github.com/erdajt/wraith/internal/runner"
	"github.com/erdajt/wraith/internal/session"
)

func TestTransformedBudgetRestoresDraftWithoutCallingProvider(t *testing.T) {
	for _, typing := range []bool{false, true} {
		t.Run(map[bool]string{false: "restore", true: "preserve-new-input"}[typing], func(t *testing.T) {
			a := fixture(t)
			a.Client.Transform = func(_ context.Context, _ string, data provider.PromptData) (provider.PromptData, error) {
				data.Options.Context = 128
				return data, nil
			}
			a.Client.HTTP.Transport = transport(func(*http.Request) (*http.Response, error) {
				t.Error("over-budget transform reached provider")
				return response(""), nil
			})
			a.Prompt.Set("inspect this workspace")
			before := len(a.Session.Messages)
			cmd := a.submit()
			if cmd == nil {
				t.Fatal("submission did not reach transformed budget check")
			}
			admitted(t, a, a.conversation)
			if typing {
				a.Prompt.Set("new draft")
			}
			a.Update(cmd())
			if typing {
				if a.popup != nil || a.held == nil {
					t.Fatal("a dialog opened over input typed since the submission")
				}
				a.openHeld(true)
			}
			if a.busy || a.popup == nil || a.popup.Kind != "overflow" {
				t.Fatalf("overflow did not enter recovery: %s", a.notice)
			}
			if typing {
				if a.Prompt.String() != "new draft" || len(a.Session.Messages) != before+1 {
					t.Fatal("recovery discarded new input or the submitted prompt")
				}
			} else if a.Prompt.String() != "inspect this workspace" || len(a.Session.Messages) != before || a.pendingPrompt == "" {
				t.Fatal("failed submission was not restored as an unsent draft")
			}
		})
	}
}

func TestTransformedBudgetPreservesCurrentEvidenceAndQueuedDraft(t *testing.T) {
	a := fixture(t)
	a.Client.Transform = func(_ context.Context, _ string, data provider.PromptData) (provider.PromptData, error) {
		data.Options.Context = 128
		return data, nil
	}
	a.Client.HTTP.Transport = transport(func(*http.Request) (*http.Response, error) {
		t.Error("over-budget transform reached provider")
		return response(""), nil
	})
	a.Session.Messages = []session.Message{{Role: "user", Content: "earlier question"}, {Role: "assistant", Content: "earlier answer"}}
	a.busy = true
	queue(t, a, "queued first")
	a.busy = false
	record := runner.Record{ID: session.ID(), Session: a.Session.ID, Agent: true, ShareOutput: true, Status: "completed", Command: "printf done", Output: "done", Finished: time.Now()}
	a.pendingRuns[record.ID] = record
	a.Prompt.Set("  submitted second  ")
	cmd := a.submit()
	if cmd == nil {
		t.Fatal("submission did not start")
	}
	admitted(t, a, a.conversation)
	result := cmd()
	committed := a.Session.Clone()
	if len(committed.Messages) != 5 || committed.Messages[2].Evidence == nil || committed.Messages[2].Evidence.ID != record.ID {
		t.Fatal("fixture did not admit evidence before both prompts")
	}
	a.runCommand("pin retained during preparation")
	queue(t, a, "queued third")
	a.Update(result)

	want := "queued first\n\n  submitted second  \n\nqueued third"
	saved, err := a.Store.Load(a.Session.ID)
	if err != nil || saved.Draft != want || a.Prompt.String() != want || len(a.queued) != 0 {
		t.Fatalf("complete rollback draft was not retained: %q, %q, %v", saved.Draft, a.Prompt.String(), err)
	}
	if !reflect.DeepEqual(saved.Messages, committed.Messages[:3]) || !slices.Contains(saved.DeliveredRuns, record.ID) || !reflect.DeepEqual(saved.SharedRuns, committed.SharedRuns) {
		t.Fatal("rollback discarded command evidence or its delivery bookkeeping")
	}
	if !slices.Contains(saved.Pins, "retained during preparation") || len(users(saved)) != 1 || saved.Title != committed.Title {
		t.Fatal("rollback reinstated stale session metadata or removed earlier prompts")
	}
}

func TestTransformedBudgetKeepsChangedTranscriptAndFailedSave(t *testing.T) {
	for _, change := range []string{"transcript", "content", "save"} {
		t.Run(change, func(t *testing.T) {
			a := fixture(t)
			a.Client.Transform = func(_ context.Context, _ string, data provider.PromptData) (provider.PromptData, error) {
				data.Options.Context = 128
				return data, nil
			}
			a.Client.HTTP.Transport = transport(func(*http.Request) (*http.Response, error) {
				t.Error("over-budget transform reached provider")
				return response(""), nil
			})
			a.Prompt.Set("keep the saved prompt")
			cmd := a.submit()
			if cmd == nil {
				t.Fatal("submission did not start")
			}
			admitted(t, a, a.conversation)
			result := cmd()
			queue(t, a, "keep the queued words")
			switch change {
			case "transcript":
				a.unanswered("newer notice", "newer notice", "newer notice")
			case "content":
				a.Session.Messages[0].Content = "changed after submission"
				a.persist("message changed")
			case "save":
				path := filepath.Join(a.Store.Root, "sessions")
				if err := os.Rename(path, path+".kept"); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			before := a.Session.Clone()
			a.Update(result)
			if !reflect.DeepEqual(a.Session.Messages, before.Messages) || a.Prompt.String() != "" || !slices.Equal(a.queued, []string{"keep the queued words"}) {
				t.Fatal("failed rollback changed the saved transcript or unsent input")
			}

			if change == "save" {
				path := filepath.Join(a.Store.Root, "sessions")
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(path+".kept", path); err != nil {
					t.Fatal(err)
				}
			}
			saved, err := a.Store.Load(a.Session.ID)
			if err != nil || !reflect.DeepEqual(saved.Messages, before.Messages) || saved.Draft != before.Draft {
				t.Fatalf("failed rollback changed persisted input: %v", err)
			}
		})
	}
}

func TestTransformedBudgetNeverRestoresIntoAnotherConversation(t *testing.T) {
	for _, returned := range []bool{false, true} {
		t.Run(map[bool]string{false: "offscreen", true: "returned with empty child claim"}[returned], func(t *testing.T) {
			a := fixture(t)
			a.Client.Transform = func(_ context.Context, _ string, data provider.PromptData) (provider.PromptData, error) {
				data.Options.Context = 128
				return data, nil
			}
			a.Client.HTTP.Transport = transport(func(*http.Request) (*http.Response, error) {
				return response(`{"done":true,"message":{"role":"assistant","content":"child answer"}}`), nil
			})
			a.Prompt.Set("the root's submitted prompt")
			cmd := a.submit()
			if cmd == nil {
				t.Fatal("submission did not start")
			}
			admitted(t, a, a.conversation)
			result := cmd()
			root := a.conversation
			child := begin(t, a, conversationSpec{Prompt: "child task", Label: "scout"})
			ended(t, a, child)
			if returned {
				child.Session.Draft = "saved child input"
				if err := a.Store.Save(child.Session); err != nil {
					t.Fatal(err)
				}
			}
			a.watch(child.Session.ID)
			shown := a.shown
			if shown == root {
				t.Fatal("fixture did not show a different conversation with an empty draft")
			}
			if returned {
				if a.Prompt.String() != "saved child input" || a.claimedPrompt() == nil {
					t.Fatal("child draft was not recovered")
				}
				a.Prompt.Set("")
				a.watch("")
			}
			a.Update(result)

			saved, err := a.Store.Load(root.Session.ID)
			if returned {
				childSaved, childErr := a.Store.Load(child.Session.ID)
				if err != nil || childErr != nil || len(users(saved)) != 0 || saved.Draft != "the root's submitted prompt" || a.Prompt.String() != saved.Draft || a.claimedPrompt() != nil || childSaved.Draft != "saved child input" {
					t.Fatalf("rollback reused another owner's empty input claim: %q, %q, %v, %v", saved.Draft, childSaved.Draft, err, childErr)
				}
				return
			}
			if err != nil || !slices.Equal(users(saved), []string{"the root's submitted prompt"}) || a.shown != shown || a.Prompt.String() != "" {
				t.Fatalf("offscreen rollback stole the shown draft or removed the submitted prompt: %v", err)
			}
			pump(t, a, "offscreen compaction", func() bool { return !root.busy })
		})
	}
}
