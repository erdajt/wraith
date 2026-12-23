package ui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/contextual"
)

func TestCapturedReplyRetiresBeforeQueuedPromptAcquiresHistory(t *testing.T) {
	a, seen := changing(t, "manual")
	runCapturedChange(t, a, func(ctx context.Context, loop func(func() tea.Cmd), reply toolReplyMsg) error {
		loop(func() tea.Cmd { return a.startCapturedChange(reply, 16<<20, 128) })
		prepared, err := captureReady(ctx, a)
		if err != nil {
			return err
		}
		loop(func() tea.Cmd {
			a.busy = true
			a.Prompt.Set("use the other host")
			a.submit()
			a.busy = false
			return a.finishHistory(prepared)
		})
		applied, err := captureReady(ctx, a)
		if err != nil {
			return err
		}
		var problem error
		loop(func() tea.Cmd {
			cmd := a.finishHistory(applied)
			next := a.historyWork
			if next == nil || next == applied.operation || next.owner != a.conversation || next.intent == nil || next.intent != a.admission || next.phase == nil {
				problem = errors.New("actual file reply did not acquire the queued prompt's history slot")
				return nil
			}
			a.finishHistory(applied)
			if a.historyWork != next || next.phase == nil {
				problem = errors.New("old completion cleared the prompt reader")
			}
			return cmd
		})
		if problem != nil {
			return problem
		}
		prompt, err := captureReady(ctx, a)
		if err != nil {
			return err
		}
		loop(func() tea.Cmd { return a.finishHistory(prompt) })
		select {
		case request := <-seen:
			replyAt, wordsAt := strings.Index(request, "wrote notes.txt"), strings.Index(request, "use the other host")
			if replyAt < 0 || wordsAt < replyAt {
				return errors.New("first continuation did not contain the reply before the queued words")
			}
		case <-ctx.Done():
			return ctx.Err()
		}
		loop(func() tea.Cmd { a.reading = false; return a.next() })
		return settled(ctx, loop, func() bool { return !a.busy })
	})

	if len(seen) != 0 || len(a.queued) != 0 {
		t.Fatal("queued prompt was duplicated or retained after admission")
	}
	for i, message := range a.Session.Messages {
		if message.Content == "use the other host" {
			if i == 0 || !strings.Contains(a.Session.Messages[i-1].Content, "wrote notes.txt") {
				t.Fatal("queued words preceded the actual tool reply")
			}
			return
		}
	}
	t.Fatal("queued prompt was not saved")
}

func TestSafeJudgeResultKeepsAnApprovalAcrossHistoryWork(t *testing.T) {
	for _, tool := range []bool{false, true} {
		t.Run(map[bool]string{false: "command", true: "tool"}[tool], func(t *testing.T) {
			a := pluginFixture(t, echoExtension)
			checks, calls := judged(t, a, `{"verdict":"safe","reason":"prints text"}`)
			auto(t, a)
			a.reading = true
			if tool {
				a.pendingTool = &contextual.ToolRequest{Tool: "extension", Name: "inspect", Arguments: []byte(`{"message":"retained"}`)}
				a.runPendingTool()
			} else {
				asks(a, ": retained")
			}
			var result tea.Msg
			select {
			case result = <-a.events:
				if _, ok := result.(judgeMsg); !ok {
					t.Fatal("expected the actual judge response")
				}
			case <-time.After(5 * time.Second):
				t.Fatal("judge response did not arrive")
			}
			child := begin(t, a, conversationSpec{Prompt: "hold history", Label: "history owner"})
			a.within(child, func() tea.Cmd { a.cancelAdmission(); return nil })
			a.Update(result)
			if a.held == nil || a.proposal == nil || len(a.jobs.Snapshot()) != 0 || a.popup != nil || len(*checks) != 1 || len(*calls) != 0 {
				t.Fatal("safe judge completion lost its pending request or ran through the history hold")
			}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			ready, err := captureReady(ctx, a)
			if err != nil {
				t.Fatal(err)
			}
			a.finishHistory(ready)
			a.stopConversation(child, "history released")

			a.openHeld(true)
			if a.historyWork != nil || a.popup == nil || a.popup.Kind != "approval" || a.proposal == nil {
				t.Fatal("retained request did not return to its real approval")
			}
			a.approvalAction("run")
			if tool {
				jobs := a.jobs.Snapshot()
				if len(jobs) != 1 {
					t.Fatal("retained tool did not start its actual invocation")
				}
				if err := runTransport(t, a, func() error {
					_, err := finished(ctx, a, jobs[0].Record.ID)
					return err
				}); err != nil {
					t.Fatal(err)
				}
			}
			finishJobs(t, a)
			drain(t, a)
			if len(*checks) != 1 || len(*calls) != 1 || !strings.Contains((*calls)[0], "command result") {
				t.Fatal("approved retained request did not complete exactly once")
			}
		})
	}
}

func TestStoppedChildWaitsForItsFinishedCommandHistory(t *testing.T) {
	a := fixture(t)
	a.Directory, a.Config.Execution.Mode = t.TempDir(), "manual"
	a.Config.Terminal.Directory = a.Directory
	replies(a, func(string) string {
		return "```wraith-run\n{\"command\":\"printf child > notes.txt\",\"reason\":\"write\",\"background\":true}\n```"
	})
	child := begin(t, a, conversationSpec{Prompt: "write a file", Label: "writer"})
	pump(t, a, "the actual child command", func() bool { return child.proposal != nil && child.held != nil })
	a.reading = true
	a.within(child, func() tea.Cmd {
		a.approve(*a.proposal)
		cmd, _ := a.startCapturedCommand(*a.proposal, 16<<20, 128)
		return cmd
	})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	for range 2 {
		ready, err := captureReady(ctx, a)
		if err != nil {
			t.Fatal(err)
		}
		a.finishHistory(ready)
	}
	jobs := a.jobs.Snapshot()
	if len(jobs) != 1 {
		t.Fatal("actual child command did not launch")
	}
	if _, err := finished(ctx, a, jobs[0].Record.ID); err != nil {
		t.Fatal(err)
	}
	a.stopConversation(child, "stop after command")
	a.within(child, a.settle)
	if child.ended || reports[child] != nil || a.background[child.Session.ID] != child {
		t.Fatal("stopped child was removed before its finished command settled")
	}
	a.advanceHistory()
	ready, err := captureReady(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	a.finishHistory(ready)
	a.within(child, a.settle)
	if child.ended || reports[child] != nil || a.pendingRuns[jobs[0].Record.ID].ID == "" {
		t.Fatal("stopped child was removed before saving its command evidence")
	}

	restore := blockDraftSave(t, a, child.Session.ID)
	defer func() {
		if restore != nil {
			restore()
		}
	}()
	a.within(child, a.advance)
	a.within(child, a.settle)
	if child.ended || reports[child] != nil || !child.owedAfter.After(time.Now()) || a.pendingRuns[jobs[0].Record.ID].ID == "" {
		t.Fatal("failed evidence save lost its stopped owner or pending result")
	}
	restore()
	restore = nil
	a.within(child, func() tea.Cmd {
		a.owedAfter = time.Time{}
		return a.advance()
	})
	saved, err := a.Store.Load(child.Session.ID)
	if err != nil || !slices.Contains(saved.DeliveredRuns, jobs[0].Record.ID) || len(a.pendingRuns) != 0 || child.busy {
		t.Fatalf("stopped child evidence did not save without waking the model: %v", err)
	}
	a.within(child, a.settle)
	if !child.ended || reports[child] == nil || reports[child].Reason != "stopped" || len(a.capturedJobs) != 0 {
		t.Fatal("settled stopped child did not release its original report")
	}
}

func TestFailedFileHistoryHoldsWorkAndRetriesItsOriginalRoot(t *testing.T) {
	for _, replaced := range []bool{false, true} {
		t.Run(map[bool]string{false: "current owner", true: "same session resumed"}[replaced], func(t *testing.T) {
			a, seen := changing(t, "manual")
			root := a.Session.ID
			runCapturedChange(t, a, func(ctx context.Context, loop func(func() tea.Cmd), reply toolReplyMsg) error {
				loop(func() tea.Cmd { return a.startCapturedChange(reply, 16<<20, 128) })
				prepared, err := captureReady(ctx, a)
				if err != nil {
					return err
				}
				path := filepath.Join(a.Store.Root, "file-history", root+".json.gz")
				if err := os.Rename(path, path+".saved"); err != nil {
					return err
				}
				if err := os.Mkdir(path, 0700); err != nil {
					return err
				}
				loop(func() tea.Cmd { return a.finishHistory(prepared) })
				applied, err := captureReady(ctx, a)
				if err != nil {
					return err
				}
				effect, err := pinnedFileImage(filepath.Join(a.Directory, "notes.txt"))
				if err != nil || string(effect.Data) != "assistant" {
					return errors.New("actual write did not precede the blocked history save")
				}

				var problem error
				loop(func() tea.Cmd {
					if replaced {
						a.resume(root)
						a.Prompt.Set("new unsent draft")
						a.notice = "new conversation notice"
					}
					a.finishHistory(applied)
					if a.historyWork != applied.operation || applied.operation.phase != nil || applied.operation.file.progress == nil || replaced && a.notice != "new conversation notice" {
						problem = errors.New("failed save lost its exact outcome or repainted a replacement owner")
					}
					if !replaced {
						a.Prompt.Set("keep this draft")
						before := a.Session.Clone()
						if a.runCommand("qa!") != nil || a.Prompt.String() != "keep this draft" || !reflect.DeepEqual(a.Session, before) || a.historyWork != applied.operation {
							problem = errors.New("forced quit changed drafts or bypassed failed history")
						}
						a.approve(proposal{Command: "printf forbidden", Continue: true})
						proposal := a.proposal
						menu := a.popup
						a.menuKey(tea.KeyMsg{Type: tea.KeyEnter})
						if a.popup != menu {
							problem = errors.New("held command decision dismissed its actual permission menu")
						}
						a.runUnasked()
						a.startChat()
						if proposal == nil || a.proposal != proposal || len(a.jobs.Snapshot()) != 0 || len(seen) != 0 {
							problem = errors.New("history hold consumed the pending proposal or started work")
						}
					}
					return nil
				})
				if problem != nil {
					return problem
				}
				if err := os.Remove(path); err != nil {
					return err
				}
				if err := os.Rename(path+".saved", path); err != nil {
					return err
				}
				if replaced {
					if err := os.WriteFile(filepath.Join(a.Store.Root, "sessions", root+".json.gz"), []byte("unreadable replaced root"), 0600); err != nil {
						return err
					}
				}
				loop(func() tea.Cmd { return a.runCommand("retry") })
				retried, err := captureReady(ctx, a)
				if err != nil {
					return err
				}
				loop(func() tea.Cmd {
					cmd := a.finishHistory(retried)
					if a.historyWork != nil || replaced && (a.notice != "new conversation notice" || a.Prompt.String() != "new unsent draft") {
						problem = errors.New("exact metadata retry remained blocked on the replacement root or changed its UI")
					}
					return cmd
				})
				history, err := a.Store.FileHistory(root)
				after, readErr := pinnedFileImage(filepath.Join(a.Directory, "notes.txt"))
				if err != nil || readErr != nil || len(history.Records) != 1 || history.Records[0].Status != "settled" || history.Records[0].After == nil || *history.Records[0].After != effect.State || after.State != effect.State || len(seen) != 0 {
					return errors.New("metadata retry repeated the write, lost its outcome or started a model")
				}
				return problem
			})
		})
	}
}
