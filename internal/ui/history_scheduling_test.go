package ui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

func TestCapturedReplyRetiresBeforeQueuedPromptAcquiresHistory(t *testing.T) {
	a, seen := changing(t)
	runCapturedChange(t, a, func(ctx context.Context, loop func(func() tea.Cmd), reply toolReplyMsg) error {
		loop(func() tea.Cmd { return a.finishCall(reply) })
		prepared, err := captureReady(ctx, a, loop)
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
		applied, err := captureReady(ctx, a, loop)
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
		prompt, err := captureReady(ctx, a, loop)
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

func TestStoppedChildWaitsForItsFinishedCommandHistory(t *testing.T) {
	a := askingApp(t)
	a.Directory = t.TempDir()
	a.Config.Terminal.Directory = a.Directory
	replies(a, func(string) string { return worksOn })
	child := asking(t, a, "writer")
	a.within(child, func() tea.Cmd {
		writing(t, a, "printf child > notes.txt", "notes.txt", true)
		return nil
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
	if child.ended || a.background[child.Session.ID] != child {
		t.Fatal("stopped child was removed before its finished command settled")
	}
	a.advanceHistory()
	ready, err := captureReady(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	a.finishHistory(ready)
	a.within(child, a.settle)
	if child.ended {
		t.Fatal("stopped child did not wait for the package of its command")
	}
	child.unheardSince = child.unheardSince.Add(-tellTime)
	a.within(child, a.settle)
	if !child.ended || reported(child).Reason != "stopped" || len(a.capturedJobs) != 0 {
		t.Fatal("settled stopped child did not release its original report")
	}
	history, err := a.Store.FileHistory(a.Session.ID)
	if err != nil || len(history.Records) != 1 || history.Records[0].Writer != child.Session.ID || history.Records[0].Status != "settled" {
		t.Fatalf("the file its command wrote is not kept: %+v, %v", history, err)
	}
}

func TestFailedFileHistoryHoldsWorkAndRetriesItsOriginalRoot(t *testing.T) {
	for _, replaced := range []bool{false, true} {
		t.Run(map[bool]string{false: "current owner", true: "same session resumed"}[replaced], func(t *testing.T) {
			a, seen := changing(t)
			root := a.Session.ID
			runCapturedChange(t, a, func(ctx context.Context, loop func(func() tea.Cmd), reply toolReplyMsg) error {
				loop(func() tea.Cmd { return a.finishCall(reply) })
				prepared, err := captureReady(ctx, a, loop)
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
				applied, err := captureReady(ctx, a, loop)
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
						a.startChat()
						if len(seen) != 0 {
							problem = errors.New("history hold started a model call")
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
				retried, err := captureReady(ctx, a, loop)
				if err != nil {
					return err
				}
				loop(func() tea.Cmd {
					cmd := a.finishHistory(retried)
					if a.historyWork != nil || replaced && (a.notice != "new conversation notice" || a.Prompt.String() != "new unsent draft") {
						problem = errors.New("exact metadata retry remained blocked on the replacement root or changed its UI")
					}
					if len(seen) != 0 {
						problem = errors.New("the held history started a model call")
					}
					return cmd
				})
				history, err := a.Store.FileHistory(root)
				after, readErr := pinnedFileImage(filepath.Join(a.Directory, "notes.txt"))
				if err != nil || readErr != nil || len(history.Records) != 1 || history.Records[0].Status != "settled" || history.Records[0].After == nil || *history.Records[0].After != effect.State || after.State != effect.State {
					return errors.New("metadata retry repeated the write or lost its outcome")
				}
				return problem
			})
		})
	}
}
