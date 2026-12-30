package ui

import (
	"context"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/session"
)

// inspected are the arguments of a call to the echo extension.
const inspected = `{"message":"alpha"}`

// echoing is a conversation in the middle of a turn whose assistant has the echo extension.
func echoing(t *testing.T, lua string) (*App, <-chan string) {
	t.Helper()
	a := pluginFixture(t, echoExtension+lua)
	seen := modelCalls(a, func(string) string { return "noted" })
	a.generation, a.agentStopped = session.ID(), false
	return a, seen
}

// TestWithNoGateEveryCallRuns asks nobody about anything when no approval is registered.
func TestWithNoGateEveryCallRuns(t *testing.T) {
	for name, arguments := range gatedCalls {
		a, seen := gatedApp(t)
		if name == "work" {
			a, seen = echoing(t, "")
			name, arguments = "inspect", inspected
		}
		cmd, _ := makes(a, name, arguments)
		if a.popup != nil || a.held != nil {
			t.Fatalf("%s asked: %q", name, a.notice)
		}
		runWorkspace(t, a, cmd, func(ctx context.Context, _ func(func() tea.Cmd)) error { return sent(ctx, seen, "alpha") })
	}
}

// TestAStoppedTurnAnswersACallNobodyWasAskedAbout covers a call that still waits for work on file history, and one
// whose refusal by a gate waits to be saved: private values in its words stay out of the conversation.
func TestAStoppedTurnAnswersACallNobodyWasAskedAbout(t *testing.T) {
	a, _ := echoing(t, "")
	a.historyWork = &historyOperation{}
	_, id := makes(a, "inspect", inspected)
	a.interrupt()
	a.historyWork = nil
	a.advance()
	if m := a.Session.Messages; len(m) != 2 || m[1].Call == nil || m[1].Call.ID != id || !strings.Contains(m[1].Content, "was not run: the turn was stopped") || a.popup != nil {
		t.Fatalf("%+v", m)
	}

	a, _ = echoing(t, "")
	a.environmentCommand("set TARGET=secret.example", false)
	a.popup = nil
	var first waits
	a.gates = []gate{first.gate()}
	makes(a, "inspect", `{"message":"wraith::TARGET"}`)
	a.visualMode = "v"
	first.settle(decision{Verdict: "deny", Text: "secret.example is out of scope", Shown: "secret.example refused"}, nil)
	a.interrupt()
	if m := a.Session.Messages; len(m) != 2 || !strings.Contains(m[1].Content, "is out of scope") || strings.Contains(m[1].Content+m[1].Shown, "secret.example") {
		t.Fatalf("%+v", m)
	}
}

// TestARequestIsPutToTheUserOnceFileHistoryIsFree asks no gate about it until then.
func TestARequestIsPutToTheUserOnceFileHistoryIsFree(t *testing.T) {
	var w waits
	a, _ := echoing(t, "")
	a.gates, a.historyWork = []gate{w.gate()}, &historyOperation{}
	makes(a, "inspect", inspected)
	if w.asked != 0 || a.taken() == nil {
		t.Fatalf("it did not wait: %q", a.notice)
	}
	a.historyWork = nil
	if a.advance(); w.asked != 1 {
		t.Fatalf("nobody was asked afterwards: %q", a.notice)
	}
}

// TestARequestSaysThatItWaitsForFileHistory tells the user what to settle, also in a conversation beside the one on
// screen, where the request itself cannot be opened yet.
func TestARequestSaysThatItWaitsForFileHistory(t *testing.T) {
	for _, how := range []string{historyUnsaved, historyUnresolved} {
		for _, fails := range []string{"before", "after", "beside"} {
			a, _ := echoing(t, "")
			a.width, a.height = 160, 40
			a.historyWork = &historyOperation{phase: &historyPhase{}}
			if how == historyUnsaved {
				a.historyWork.command = &commandCaptureWork{}
			}
			if fails == "before" {
				a.historyWork.phase = nil
			}
			makes(a, "inspect", inspected)
			a.historyWork.phase = nil
			if fails == "beside" {
				asking := a.conversation
				a.background = map[string]*conversation{asking.Session.ID: asking}
				a.conversation = &conversation{Session: session.New("other")}
				a.shown = a.conversation
			}
			if line, _, _ := a.workspaceNotice(a.Config.Palette(), false); !strings.Contains(line, "waiting · "+how) || strings.Contains(line, "/pending") {
				t.Fatalf("%s, %s: the status line says %q", how, fails, line)
			}
			if a.runCommand("pending"); a.notice != how {
				t.Fatalf("%s, %s: /pending says %q", how, fails, a.notice)
			}
			a.historyWork = nil
		}
	}
}

// TestRetrySettlesFileHistoryBesideARunningReply does not cancel a reply for work that belongs to another conversation.
func TestRetrySettlesFileHistoryBesideARunningReply(t *testing.T) {
	a := fixture(t)
	for _, unsettled := range []bool{true, false} {
		cancelled := false
		a.busy, a.cancel, a.historyWork = true, func() { cancelled = true }, nil
		if unsettled {
			a.historyWork = &historyOperation{}
		}
		if a.runCommand("retry"); cancelled == unsettled {
			t.Fatalf("unsettled %t: the reply was cancelled %t", unsettled, cancelled)
		}
	}
	a.busy, a.historyWork = false, nil
}
