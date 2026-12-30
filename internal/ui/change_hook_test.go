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

// TestADecidedChangeWaitsForOtherWorkOnFileHistory does not take the place of that work and is written after it.
func TestADecidedChangeWaitsForOtherWorkOnFileHistory(t *testing.T) {
	for _, admitting := range []bool{false, true} {
		a, seen := changing(t)
		runCapturedChange(t, a, func(ctx context.Context, loop func(func() tea.Cmd), reply toolReplyMsg) error {
			loop(func() tea.Cmd {
				a.historyWork = &historyOperation{phase: &historyPhase{}}
				if admitting {
					a.historyWork, a.admission = nil, &promptAdmission{session: a.Session.ID, directAt: -1}
				}
				other := a.historyWork
				cmd := a.finishCall(reply)
				if a.historyWork != other || a.offered() == nil || a.offered().committing {
					t.Error("the write took the place of other work")
				}
				a.historyWork, a.admission, a.reading = nil, nil, false
				return tea.Batch(cmd, a.next())
			})
			return sent(ctx, seen, "wrote notes.txt")
		})
		if data, _ := os.ReadFile(filepath.Join(a.Directory, "notes.txt")); string(data) != "assistant" {
			t.Fatalf("admitting %t: the file holds %q", admitting, data)
		}
	}
}

// TestAWriteIsToldWhenTheToolsAreLoadedAgainMeanwhile covers a conversation whose write ends after the reload, also
// when the file could not be checked afterwards. the turn ends there, and the request behind it is told that it did not
// start.
func TestAWriteIsToldWhenTheToolsAreLoadedAgainMeanwhile(t *testing.T) {
	for want, failure := range map[string]error{"the file change was applied": nil, "could not be verified": errors.New("no space left")} {
		a, _ := changing(t)
		var id string
		runCapturedChange(t, a, func(ctx context.Context, loop func(func() tea.Cmd), reply toolReplyMsg) error {
			loop(func() tea.Cmd {
				id = a.taken().ID
				a.calls = append(a.calls, &pendingCall{Call: session.Call{ID: "behind", Name: "put"}})
				return a.finishCall(reply)
			})
			for step := range 2 {
				ready, err := captureReady(ctx, a, loop)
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
