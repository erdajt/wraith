package ui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/session"
)

// TestAnEditOfAProposedChangeWaitsForFileHistory writes the user's text once when the work before it is done. a stop
// meanwhile leaves the file alone, keeps the edit and says that nothing was written.
func TestAnEditOfAProposedChangeWaitsForFileHistory(t *testing.T) {
	for _, stopped := range []bool{false, true} {
		a, seen := changing(t, "manual")
		a.Config.Editor = []string{"sh", "-c", `printf 'edited\n' > "$1"`, "editor"}
		var id, file string
		runCapturedEditor(t, a, put(a, "notes.txt", "proposed"), func(ctx context.Context, loop func(func() tea.Cmd), _ <-chan editedMsg) error {
			if err := offeredChange(ctx, loop, a); err != nil {
				return err
			}
			loop(func() tea.Cmd {
				id = a.taken().ID
				cmd := a.changeAction("edit")
				a.historyWork = &historyOperation{phase: &historyPhase{}}
				return cmd
			})
			if err := settled(ctx, loop, func() bool { return a.pendingFileEdit != nil }); err != nil {
				return err
			}
			loop(func() tea.Cmd {
				file = a.pendingFileEdit.file.editor.message.File.Path
				if stopped {
					a.interrupt()
				}
				a.historyWork = nil
				return a.advanceHistory()
			})
			if !stopped {
				return sent(ctx, seen, "the user changed your text")
			}
			return settled(ctx, loop, func() bool { return a.pendingFileEdit == nil && a.historyWork == nil })
		})

		written, err := os.ReadFile(filepath.Join(a.Directory, "notes.txt"))
		told := answersTo(a.Session, id)
		if len(told) != 1 || a.taken() != nil {
			t.Fatalf("stopped %t: the call was not answered once: %+v", stopped, told)
		}
		if !stopped && string(written) != "edited\n" {
			t.Fatalf("the edit was not written: %q %v", written, err)
		}
		_, kept := os.Stat(file)
		if stopped && (!errors.Is(err, os.ErrNotExist) || kept != nil || !strings.Contains(told[0].Content, "before it was written")) {
			t.Fatalf("the stopped edit: wrote %q, kept %v, told %q", written, kept, told[0].Content)
		}
	}
}

// TestAStricterModeTakesBackAChangeNobodyAllowed does not claim that the user declined it, to that call or to the one
// behind it. a change that is written already stays written and is told as such.
func TestAStricterModeTakesBackAChangeNobodyAllowed(t *testing.T) {
	for _, written := range []bool{false, true} {
		a, seen := changing(t, "auto")
		var id string
		runCapturedChange(t, a, func(ctx context.Context, loop func(func() tea.Cmd), reply toolReplyMsg) error {
			loop(func() tea.Cmd {
				id = a.taken().ID
				if !written {
					a.calls = append(a.calls, &pendingCall{Call: session.Call{ID: "behind", Name: "put"}})
				}
				return a.finishCall(reply)
			})
			for step := range 2 {
				ready, err := captureReady(ctx, a)
				if err != nil {
					return err
				}
				loop(func() tea.Cmd {
					if !written || step == 1 {
						a.Config.Execution.Mode = "manual"
					}
					return a.finishHistory(ready)
				})
			}
			if written {
				return sent(ctx, seen, "wrote notes.txt")
			}
			return nil
		})
		_, err := os.Stat(filepath.Join(a.Directory, "notes.txt"))
		told := answersTo(a.Session, id)
		if len(told) != 1 || written != (err == nil) || !written && !strings.Contains(told[0].Content, "something changed in the workspace before it was written") {
			t.Fatalf("written %t: %v %+v", written, err, told)
		}
		for _, m := range a.Session.Messages {
			if strings.Contains(m.Content, "declined") {
				t.Fatalf("written %t: nobody declined: %q", written, m.Content)
			}
		}
		last := a.Session.Messages[len(a.Session.Messages)-1].Content
		if !written && (!a.agentStopped || len(a.calls) != 0 || !strings.Contains(last, "did not start: the turn was stopped") || !strings.HasPrefix(a.notice, "something changed in the workspace")) {
			t.Fatalf("the turn went on: %q, told %q", a.notice, last)
		}
	}
}

// TestAChangeTheUserAllowedDoesNotCount covers one that is written and one that cannot be any more.
func TestAChangeTheUserAllowedDoesNotCount(t *testing.T) {
	for _, moved := range []bool{false, true} {
		a, seen := changing(t, "manual")
		file := filepath.Join(a.Directory, "notes.txt")
		want := "wrote notes.txt"
		runWorkspace(t, a, put(a, "notes.txt", "after"), func(ctx context.Context, loop func(func() tea.Cmd)) error {
			if err := offeredChange(ctx, loop, a); err != nil {
				return err
			}
			if moved {
				want = "changed while the change waited"
				if err := os.WriteFile(file, []byte("someone else"), 0o600); err != nil {
					return err
				}
			}
			loop(func() tea.Cmd { return a.changeAction("apply") })
			return sent(ctx, seen, want)
		})
		if a.toolCalls != 0 {
			t.Fatalf("moved %t: %d calls were counted", moved, a.toolCalls)
		}
	}
}

// TestAReadAndAChangeInOneReplyAreDecidedOnApart asks about both, one after the other.
func TestAReadAndAChangeInOneReplyAreDecidedOnApart(t *testing.T) {
	a, seen := changing(t, "manual")
	file := filepath.Join(a.Directory, "notes.txt")
	runCapturedChange(t, a, func(ctx context.Context, loop func(func() tea.Cmd), reply toolReplyMsg) error {
		var err error
		loop(func() tea.Cmd {
			call := a.made()
			call.returning.close()
			call.returning = returning{}
			reply.read = &fileRead{Path: "other.txt"}
			a.finishCall(reply)
			if a.popup == nil || a.popup.Kind != "read" {
				err = errors.New("the read was not asked about first")
				return nil
			}
			a.readAction("allow")
			if _, missing := os.Stat(file); a.popup == nil || a.popup.Kind != "change" || missing == nil {
				err = errors.New("allowing the read decided on the change")
				return nil
			}
			return a.changeAction("apply")
		})
		if err != nil {
			return err
		}
		for range 2 {
			ready, err := captureReady(ctx, a)
			if err != nil {
				return err
			}
			loop(func() tea.Cmd { return a.finishHistory(ready) })
		}
		return sent(ctx, seen, "wrote notes.txt")
	})
	if data, _ := os.ReadFile(file); string(data) != "assistant" {
		t.Fatalf("the file holds %q", data)
	}
}

// TestWithNoHookAChangeIsWritten has the core write what a tool proposes when nothing decides on it.
func TestWithNoHookAChangeIsWritten(t *testing.T) {
	a, seen := changing(t, "manual")
	a.returns = nil
	runWorkspace(t, a, put(a, "notes.txt", "after"), func(ctx context.Context, _ func(func() tea.Cmd)) error {
		return sent(ctx, seen, "wrote notes.txt")
	})
	if data, _ := os.ReadFile(filepath.Join(a.Directory, "notes.txt")); string(data) != "after" || a.popup != nil {
		t.Fatalf("the file holds %q", data)
	}
}

// TestApplyWaitsWithTheQuestionOpen does not take a decision that could not be acted on.
func TestApplyWaitsWithTheQuestionOpen(t *testing.T) {
	a, _ := changing(t, "manual")
	runCapturedChange(t, a, func(_ context.Context, loop func(func() tea.Cmd), reply toolReplyMsg) error {
		loop(func() tea.Cmd {
			asked := a.popup
			for _, want := range []string{"file history is busy", "a new prompt is waiting"} {
				a.historyWork, a.admission = nil, &promptAdmission{session: a.Session.ID, directAt: -1}
				if want == "file history is busy" {
					a.historyWork, a.admission = &historyOperation{}, nil
				}
				a.changeAction("apply")
				if a.popup != asked || reply.change.settle == nil || reply.change.committing || !strings.Contains(a.notice, want) {
					t.Errorf("the change was decided on: %q", a.notice)
				}
			}
			a.historyWork, a.admission = nil, nil
			return nil
		})
		return nil
	})
}

// TestADeclinedChangeSaysWhenItCouldNotBeSaved keeps the failure on the status line, which names the decline otherwise.
func TestADeclinedChangeSaysWhenItCouldNotBeSaved(t *testing.T) {
	for _, fails := range []bool{false, true} {
		a, _ := changing(t, "manual")
		want := "change declined"
		runCapturedChange(t, a, func(_ context.Context, loop func(func() tea.Cmd), _ toolReplyMsg) error {
			loop(func() tea.Cmd {
				if fails {
					blocked := filepath.Join(t.TempDir(), "blocked")
					if err := os.WriteFile(blocked, nil, 0o600); err != nil {
						t.Error(err)
					}
					a.Store.Root, want = blocked, "save failed: "
				}
				a.changeAction("cancel")
				if !strings.HasPrefix(a.notice, want) {
					t.Errorf("fails %t: the status line says %q", fails, a.notice)
				}
				return nil
			})
			return nil
		})
	}
}

// TestTheUserSeesTheChangeAsTheHooksBeforeLeftIt draws the text that will be written, also after an edit of it.
func TestTheUserSeesTheChangeAsTheHooksBeforeLeftIt(t *testing.T) {
	a, seen := changing(t, "manual")
	a.Config.Editor = []string{"sh", "-c", `printf 'edited\n' > "$1"`, "editor"}
	formats := returnHook{"format", func(_ context.Context, reply toolReplyMsg, settle func(toolReplyMsg, decision, error) tea.Cmd) tea.Cmd {
		reply.change.Content = "formatted by a hook"
		return settle(reply, decision{Verdict: "allow"}, nil)
	}}
	a.returns = append([]returnHook{formats}, a.returns...)
	runCapturedEditor(t, a, put(a, "notes.txt", "proposed"), func(ctx context.Context, loop func(func() tea.Cmd), _ <-chan editedMsg) error {
		if err := offeredChange(ctx, loop, a); err != nil {
			return err
		}
		loop(func() tea.Cmd {
			if shown := a.offered().unified; !strings.Contains(shown, "+formatted by a hook") || strings.Contains(shown, "proposed") {
				t.Errorf("the question shows %q", shown)
			}
			return a.changeAction("edit")
		})
		return sent(ctx, seen, "the user changed your text")
	})
	if found := answers(a); len(found) != 1 || !strings.Contains(found[0].Evidence.Diff, "+edited") {
		t.Fatalf("the row shows another diff: %+v", found)
	}
}

// TestAChangeThatCannotBeMadeIsAFailedCall does not pass on what the tool said it did, with and without hooks.
func TestAChangeThatCannotBeMadeIsAFailedCall(t *testing.T) {
	for _, hooks := range []bool{true, false} {
		a, seen := changing(t, "manual")
		if !hooks {
			a.returns = nil
		}
		if err := os.WriteFile(filepath.Join(a.Directory, "notes.txt"), []byte("same"), 0o600); err != nil {
			t.Fatal(err)
		}
		runWorkspace(t, a, put(a, "notes.txt", "same"), func(ctx context.Context, _ func(func() tea.Cmd)) error {
			return sent(ctx, seen, "already holds exactly this text")
		})
		if found := answers(a); len(found) != 1 || strings.Contains(found[0].Content, "wrote notes.txt") || found[0].Evidence.Output != "" {
			t.Fatalf("hooks %t: %+v", hooks, found)
		}
	}
}

// TestADecidedChangeWaitsForOtherWorkOnFileHistory does not take the place of that work and is written after it.
func TestADecidedChangeWaitsForOtherWorkOnFileHistory(t *testing.T) {
	for _, admitting := range []bool{false, true} {
		a, seen := changing(t, "dangerous")
		late := &replying{}
		a.returns = append(a.returns, late.hook())
		other := &historyOperation{phase: &historyPhase{}}
		runWorkspace(t, a, put(a, "notes.txt", "after"), func(ctx context.Context, loop func(func() tea.Cmd)) error {
			if err := settled(ctx, loop, func() bool { return late.asked == 1 }); err != nil {
				return err
			}
			loop(func() tea.Cmd {
				a.historyWork, a.admission = other, nil
				if admitting {
					a.historyWork, a.admission = nil, &promptAdmission{session: a.Session.ID, directAt: -1}
				}
				other := a.historyWork
				cmd := late.settle(late.reply, decision{Verdict: "allow"}, nil)
				if a.historyWork != other || a.offered() == nil || a.offered().committing {
					t.Error("the write took the place of other work")
				}
				if a.changeEdited("too late"); a.notice != "the change is no longer waiting" {
					t.Errorf("a decided change took an edit: %q", a.notice)
				}
				a.historyWork, a.admission = nil, nil
				return cmd
			})
			return sent(ctx, seen, "wrote notes.txt")
		})
		if data, _ := os.ReadFile(filepath.Join(a.Directory, "notes.txt")); string(data) != "after" {
			t.Fatalf("admitting %t: the file holds %q", admitting, data)
		}
	}
}

// TestAWriteIsToldWhenTheToolsAreLoadedAgainMeanwhile covers a conversation whose write ends after the reload, also when
// the file could not be checked afterwards. the turn ends there, and the request behind it is told that it did not start.
func TestAWriteIsToldWhenTheToolsAreLoadedAgainMeanwhile(t *testing.T) {
	for want, failure := range map[string]error{"the file change was applied": nil, "could not be verified": errors.New("no space left")} {
		a, _ := changing(t, "manual")
		var id string
		runCapturedChange(t, a, func(ctx context.Context, loop func(func() tea.Cmd), _ toolReplyMsg) error {
			loop(func() tea.Cmd {
				id = a.taken().ID
				a.calls = append(a.calls, &pendingCall{Call: session.Call{ID: "behind", Name: "put"}})
				return a.changeAction("apply")
			})
			for step := range 2 {
				ready, err := captureReady(ctx, a)
				if err != nil {
					return err
				}
				loop(func() tea.Cmd {
					if step == 1 {
						a.made().runtime = &plugin.Runtime{}
						result := <-ready.phase.result
						result.mutation.err = failure
						ready.phase.result <- result
					}
					return a.finishHistory(ready)
				})
			}
			return nil
		})
		data, _ := os.ReadFile(filepath.Join(a.Directory, "notes.txt"))
		if told := answersTo(a.Session, id); string(data) != "assistant" || len(told) != 1 || !strings.Contains(told[0].Content, want) {
			t.Fatalf("%s: %q %+v", want, data, told)
		}
		if last := a.Session.Messages[len(a.Session.Messages)-1]; !a.agentStopped || len(a.calls) != 0 || !strings.Contains(last.Content, "1 more of the requests in that answer did not start") {
			t.Fatalf("%s: the request behind it: %+v", want, last)
		}
	}
}
