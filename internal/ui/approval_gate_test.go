package ui

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/provider"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/variables"
)

// askedCalls is one call of each kind that is put to the user in manual mode.
var askedCalls = map[string]string{"inspect": `{"message":"alpha"}`, "request_command": `{"command":"printf alpha","reason":"test"}`}

// approvalApp is a conversation in the middle of a turn in manual mode, with no input that would hold a dialog back.
func approvalApp(t *testing.T, lua string) (*App, <-chan string) {
	t.Helper()
	a := pluginFixture(t, echoExtension+lua)
	a.Config.Execution.Mode = "manual"
	seen := modelCalls(a, func(string) string { return "noted" })
	a.generation, a.agentStopped = session.ID(), false
	return a, seen
}

// TestWhatTheUserApprovedIsWhatRuns starts a call once, as edited and with its output hidden, asks nothing twice,
// and leaves its result under the id of the call without counting it.
func TestWhatTheUserApprovedIsWhatRuns(t *testing.T) {
	for name, arguments := range askedCalls {
		a, _ := approvalApp(t, "")
		_, id := makes(a, name, arguments)
		if a.popup == nil || a.popup.Kind != "approval" || a.taken() == nil || len(a.jobs.Snapshot()) != 0 {
			t.Fatalf("%s did not ask: %q", name, a.notice)
		}
		a.proposal.HideOutput = true
		a.approvalAction("edit")
		edited := map[string]string{"inspect": `{"message":"beta"}`, "request_command": "printf beta"}[name]
		if err := os.WriteFile(a.editorFile.Path, []byte(edited), 0600); err != nil {
			t.Fatal(err)
		}
		cmd, _ := a.finishEdit(editedMsg{Kind: map[string]string{"inspect": "extension-tool", "request_command": "run"}[name], File: a.editorFile})
		jobs := a.jobs.Snapshot()
		if len(jobs) != 1 || !strings.Contains(jobs[0].Record.Command, "beta") || strings.Contains(jobs[0].Record.Command, "alpha") || !jobs[0].Record.OutputHidden || a.proposal != nil || a.popup != nil || a.taken() != nil {
			t.Fatalf("%s: what was approved is not what runs: %+v popup=%v", name, jobs, a.popup)
		}
		runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
			return settled(ctx, loop, func() bool { return len(a.Session.Messages) == 3 && !a.busy })
		})
		if m := a.Session.Messages; m[1].Call == nil || m[1].Call.ID != id || m[1].Evidence == nil || !m[1].Evidence.Hidden || a.toolCalls != 0 {
			t.Fatalf("%s: the result does not answer the call: %+v, %d counted", name, m[1], a.toolCalls)
		}
	}
}

// TestADeclinedOrStoppedCallIsAnsweredOnce tells the model under the id of the call why nothing ran and ends the
// turn without another request, whichever way the user ended it.
func TestADeclinedOrStoppedCallIsAnsweredOnce(t *testing.T) {
	for name, arguments := range askedCalls {
		for how, end := range map[string]struct {
			do   func(*App)
			told string
		}{
			"declined": {func(a *App) { a.approvalAction("cancel") }, "the user declined"},
			"closed":   {func(a *App) { a.menuKey(tea.KeyMsg{Type: tea.KeyEsc}) }, "the user declined"},
			"stopped":  {func(a *App) { a.interrupt() }, "the turn was stopped before it was decided on"},
		} {
			a, seen := approvalApp(t, "")
			_, id := makes(a, name, arguments)
			end.do(a)
			a.advance()
			m := a.Session.Messages
			if len(m) != 2 || m[1].Call == nil || m[1].Call.ID != id || !strings.Contains(m[1].Content, end.told) || m[1].Shown == "" {
				t.Fatalf("%s %s: %+v", name, how, m)
			}
			if !a.agentStopped || a.toolCalls != 0 || a.proposal != nil || a.popup != nil || a.held != nil || a.taken() != nil || a.busy || len(seen) != 0 || len(a.jobs.Snapshot()) != 0 {
				t.Fatalf("%s %s: the turn went on: %q", name, how, a.notice)
			}
		}
	}
}

// TestADeclineThatCouldNotBeSavedSaysSo keeps the failure on the status line, for a request of a call and one without.
func TestADeclineThatCouldNotBeSavedSaysSo(t *testing.T) {
	for _, called := range []bool{true, false} {
		for _, fails := range []bool{false, true} {
			a, _ := approvalApp(t, "")
			if called {
				makes(a, "request_command", askedCalls["request_command"])
			} else {
				a.proposal = &proposal{Command: "printf alpha", Continue: true}
			}
			want := "command declined"
			if fails {
				blocked := filepath.Join(t.TempDir(), "blocked")
				if err := os.WriteFile(blocked, nil, 0o600); err != nil {
					t.Fatal(err)
				}
				a.Store.Root, want = blocked, "save failed: "
			}
			a.declineCommand()
			if !strings.HasPrefix(a.notice, want) || a.proposal != nil || !a.agentStopped {
				t.Fatalf("called %t, fails %t: the status line says %q", called, fails, a.notice)
			}
		}
	}
}

// TestACallThatCannotBePreparedIsToldAndTheTurnGoesOn does not leave the assistant waiting for a request nobody saw.
func TestACallThatCannotBePreparedIsToldAndTheTurnGoesOn(t *testing.T) {
	for _, mode := range []string{"manual", "dangerous"} {
		a, seen := approvalApp(t, "")
		a.dangerous = mode == "dangerous"
		_, id := makes(a, "request_command", `{"command":"echo wraith::NOBODY","reason":"test"}`)
		drain(t, a)
		if m := a.Session.Messages; len(m) != 3 || m[1].Call == nil || m[1].Call.ID != id || !strings.Contains(m[1].Content, "did not run: command cannot run") && !strings.Contains(m[1].Content, "NOBODY") || len(seen) != 1 || a.agentStopped {
			t.Fatalf("%s: %+v, %d requests", mode, m, len(seen))
		}
	}
}

// TestACompactionThatIsDueComesBeforeTheApproval asks about the command afterwards, also when the compaction fails.
func TestACompactionThatIsDueComesBeforeTheApproval(t *testing.T) {
	for _, fails := range []bool{false, true} {
		a, _ := approvalApp(t, "")
		a.Config.Compact.Mode, a.Config.Compact.Threshold = "ask", 0
		makes(a, "request_command", askedCalls["request_command"])
		if a.popup == nil || a.popup.Kind != "compact" || a.taken() == nil {
			t.Fatalf("the compaction was not asked about first: %+v", a.popup)
		}
		a.popup = nil
		a.busy, a.compacting = true, true
		a.advance()
		done := compactMsg{owner: a.conversation, Session: a.Session.Clone()}
		if fails {
			done.Err = errors.New("no memory")
		}
		a.finishCompact(done)
		a.advance()
		if a.popup == nil || a.popup.Kind != "approval" || a.proposal == nil || a.taken() == nil {
			t.Fatalf("fails %t: the command lost its approval: %q", fails, a.notice)
		}
		a.approvalAction("run")
		if len(a.jobs.Snapshot()) != 1 || a.taken() != nil {
			t.Fatalf("fails %t: the approved command did not run: %q", fails, a.notice)
		}
	}
}

// TestAPolicyChangedWhileAnApprovedCommandWaitedIsAskedAgain launches nothing a command policy of now has not seen.
func TestAPolicyChangedWhileAnApprovedCommandWaitedIsAskedAgain(t *testing.T) {
	a, _ := approvalApp(t, `
wraith.commands.create("guard", function() wraith.hooks.add("before_command", function() return {decision="deny",reason="outside scope"} end) end)`)
	var later waits
	a.gates = append(a.gates, later.gate())
	makes(a, "request_command", askedCalls["request_command"])
	a.approvalAction("run")
	if later.asked != 1 || len(a.jobs.Snapshot()) != 0 || a.proposal != nil {
		t.Fatalf("the command did not wait for the second gate: asked %d", later.asked)
	}
	applyPluginEvents(t, a, a.callPlugin(a.pluginManifest.Commands[0].Callback, "", ""))
	cmd := later.settle(decision{Verdict: "allow"}, nil)
	if cmd == nil || len(a.jobs.Snapshot()) != 0 {
		t.Fatal("the command was launched past a policy it was never shown to")
	}
	a.Update(cmd())
	if last := a.Session.Messages[len(a.Session.Messages)-1]; len(a.jobs.Snapshot()) != 0 || !strings.Contains(last.Content, "outside scope") {
		t.Fatalf("the policy did not decide: %q", last.Content)
	}
}

// TestARequestAsksAgainWhenPrivateValuesChange replaces an open question instead of running what was asked about
// with other values, in a dialog and as a row.
func TestARequestAsksAgainWhenPrivateValuesChange(t *testing.T) {
	for _, mode := range []string{"manual", "blocks"} {
		a, _ := approvalApp(t, "")
		a.Config.Execution.Mode = mode
		a.environmentCommand("set TARGET=first.example", false)
		a.popup = nil
		makes(a, "request_command", `{"command":"printf wraith::TARGET","reason":"test"}`)
		a.environmentCommand("set TARGET=second.example", false)
		a.popup = nil
		a.advance()
		a.openHeld(true)
		if a.proposal == nil || a.popup == nil || !strings.Contains(a.proposal.Resolved, "second.example") || len(a.jobs.Snapshot()) != 0 {
			t.Fatalf("%s: the request was not asked about again: %+v %q", mode, a.proposal, a.notice)
		}
	}
}

// TestWithNoGateEveryCallRuns asks nobody about anything when no approval is registered.
func TestWithNoGateEveryCallRuns(t *testing.T) {
	for name, arguments := range gatedCalls {
		a, seen := gatedApp(t)
		a.gates = nil
		if name == "work" {
			a, seen = approvalApp(t, "")
			a.gates, name, arguments = nil, "inspect", askedCalls["inspect"]
		}
		cmd, _ := makes(a, name, arguments)
		if a.popup != nil || a.held != nil {
			t.Fatalf("%s asked: %q", name, a.notice)
		}
		runWorkspace(t, a, cmd, func(ctx context.Context, _ func(func() tea.Cmd)) error { return sent(ctx, seen, "alpha") })
	}
}

// TestTheUsersOwnCommandTakesThePlaceOfAWaitingCall answers the call and leaves nothing of it behind.
func TestTheUsersOwnCommandTakesThePlaceOfAWaitingCall(t *testing.T) {
	for name, arguments := range askedCalls {
		a, _ := approvalApp(t, "")
		a.Config.Execution.Mode = "blocks"
		_, id := makes(a, name, arguments)
		a.setAside()
		m := a.Session.Messages
		if a.taken() != nil || a.proposal != nil || a.held != nil || len(m) != 2 || m[1].Call == nil || m[1].Call.ID != id {
			t.Fatalf("%s: %+v", name, m)
		}
	}
}

// TestSeveralCallsAreDecidedOnInTheirOrder asks about the second call once the first has its result.
func TestSeveralCallsAreDecidedOnInTheirOrder(t *testing.T) {
	a, _ := approvalApp(t, "")
	answer := said("looking")
	for _, word := range []string{"one", "two"} {
		answer.Calls = append(answer.Calls, session.Call{Name: "request_command", Arguments: json.RawMessage(`{"command":"printf ` + word + `","reason":"test"}`)})
	}
	a.receive(streamMsg{Serial: a.streamSerial, Final: true, Chunk: answer})
	if a.proposal == nil || a.proposal.Command != "printf one" {
		t.Fatal("the first call did not ask")
	}
	first := a.approvalAction("run")
	runWorkspace(t, a, first, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		return settled(ctx, loop, func() bool { return a.proposal != nil })
	})
	if m := a.Session.Messages; a.proposal == nil || a.proposal.Command != "printf two" || len(m) != 3 || m[1].Evidence == nil || !strings.Contains(m[1].Evidence.Command, "printf one") {
		t.Fatalf("the second call did not ask after the first: %+v", m)
	}
}

// TestTheUsersOwnCommandKeepsItsDialogFromAWaitingCall runs what the open dialog shows when a call that had to wait
// for other work becomes free behind it, and asks about the call afterwards.
func TestTheUsersOwnCommandKeepsItsDialogFromAWaitingCall(t *testing.T) {
	for _, mode := range []string{"manual", "dangerous"} {
		a, _ := approvalApp(t, "")
		a.dangerous = mode == "dangerous"
		a.historyWork = &historyOperation{}
		makes(a, "inspect", askedCalls["inspect"])
		if a.proposal != nil || a.taken() == nil {
			t.Fatal("the call did not wait for the work on file history")
		}
		a.approve(proposal{Command: "printf mine", Source: "edited-block"})
		a.historyWork = nil
		a.runCall()
		if a.popup == nil || a.popup.Kind != "approval" || a.proposal == nil || a.proposal.Command != "printf mine" || len(a.jobs.Snapshot()) != 0 {
			t.Fatalf("%s: the call took the dialog of the user's command: %+v", mode, a.proposal)
		}
		a.menuKey(tea.KeyMsg{Type: tea.KeyEnter})
		if jobs := a.jobs.Snapshot(); len(jobs) != 1 || jobs[0].Record.Command != "printf mine" {
			t.Fatalf("%s: the dialog ran something else: %+v", mode, jobs)
		}
		if a.taken() == nil {
			t.Fatalf("%s: the call was lost", mode)
		}
	}
}

// TestAWaitingRequestOutlivesACompactionThatDoesNotHappen keeps a request and brings its question back when the
// user keeps an oversized draft, when a compaction cannot start, and when one fails behind an open menu.
func TestAWaitingRequestOutlivesACompactionThatDoesNotHappen(t *testing.T) {
	for how, end := range map[string]func(*App){
		"draft kept": func(a *App) { a.popup = nil; a.declineOverflow(); a.reoffer() },
		"third decline": func(a *App) {
			a.popup, a.loading, a.Session.Declines = nil, true, 2
			a.declineCompact()
			a.loading = false
		},
		"yes": func(a *App) {
			a.compactQuestion("compaction", "compact", "compact?", item{"yes", "yes", ""}, item{"no", "no", ""}, a.declineCompact).open()
			a.loading = true
			a.menuKey(key("y"))
			a.loading = false
		},
		"failed behind a menu": func(a *App) {
			a.popup, a.busy, a.compacting = &menu{Kind: "help"}, true, true
			a.finishCompact(compactMsg{owner: a.conversation, Session: a.Session.Clone(), Err: errors.New("no memory")})
			a.popup = nil
		},
		"not sent behind a menu": func(a *App) {
			a.popup, a.busy, a.compacting = &menu{Kind: "help"}, true, true
			a.finishCompact(compactMsg{owner: a.conversation, Session: a.Session.Clone(), Err: provider.ErrWithheld})
			a.popup = nil
		},
	} {
		for name, arguments := range askedCalls {
			a, _ := approvalApp(t, "")
			makes(a, name, arguments)
			request := a.proposal.Command
			end(a)
			a.openHeld(true)
			if a.popup == nil || a.popup.Kind != "approval" || a.proposal == nil || a.proposal.Command != request || a.taken() == nil || a.agentStopped {
				t.Fatalf("%s, %s: the request is gone: popup=%+v %q", how, name, a.popup, a.notice)
			}
			a.approvalAction("run")
			if len(a.jobs.Snapshot()) != 1 {
				t.Fatalf("%s, %s: the request does not run: %q", how, name, a.notice)
			}
		}
	}
}

// TestADeclineStandsWhileItWaits does not ask again about a request the user declined before the conversation was
// free, and still tells the model so when the turn is stopped then.
func TestADeclineStandsWhileItWaits(t *testing.T) {
	for _, stops := range []bool{false, true} {
		a, _ := approvalApp(t, "")
		makes(a, "request_command", askedCalls["request_command"])
		a.visualMode = "v"
		a.approvalAction("cancel")
		if len(a.Session.Messages) != 1 {
			t.Fatal("the decline did not wait for the selection")
		}
		a.Variables = variables.NewSnapshot([]variables.Entry{{Name: "TARGET", Value: "new.example"}}, nil)
		if stops {
			a.interrupt()
		}
		a.visualMode = ""
		a.advance()
		if m := a.Session.Messages; len(m) != 2 || !strings.Contains(m[1].Content, "the user declined") || a.popup != nil || a.held != nil || a.proposal != nil || !a.agentStopped {
			t.Fatalf("stopped %t: %+v", stops, m)
		}
	}
}

// TestAStoppedCheckAnswersItsCall tells the model that nothing ran when an agent is stopped while auto mode checks.
func TestAStoppedCheckAnswersItsCall(t *testing.T) {
	for name, arguments := range askedCalls {
		a, _ := approvalApp(t, "")
		a.Config.Execution.Mode = "auto"
		if name == "request_command" {
			arguments = `{"command":"touch alpha","reason":"test"}`
		}
		_, id := makes(a, name, arguments)
		if !a.busy || a.phase != judgePhase {
			t.Fatalf("%s is not being checked", name)
		}
		a.stopAgent("extension")
		if m := a.Session.Messages; len(m) != 2 || m[1].Call == nil || m[1].Call.ID != id {
			t.Fatalf("%s: %+v", name, m)
		}
		a.cancel()
		drain(t, a)
	}
}

// TestTheLimitIsNotAppliedToARequestAlreadyPutToTheUser runs what the user approves after a change to a mode with a
// limit the turn has reached.
func TestTheLimitIsNotAppliedToARequestAlreadyPutToTheUser(t *testing.T) {
	a, _ := approvalApp(t, "")
	a.toolCalls = a.Config.Execution.ToolCalls
	makes(a, "request_command", askedCalls["request_command"])
	a.Config.Execution.Mode = "auto"
	a.advance()
	a.approvalAction("run")
	if len(a.jobs.Snapshot()) != 1 {
		t.Fatalf("an approved command was refused: %q", a.notice)
	}
}

// TestTheCheckSeesReferencesOfAToolCall never sends a private value to the model that checks a request.
func TestTheCheckSeesReferencesOfAToolCall(t *testing.T) {
	a := pluginFixture(t, echoExtension)
	a.environmentCommand(`set TARGET='lab"private'`, false)
	a.popup = nil
	checks, _ := judged(t, a, `{"verdict":"unsure","reason":"said so"}`)
	auto(t, a)
	requestsTool(a, "inspect", `{"message":"host wraith::TARGET"}`)
	drain(t, a)
	if len(*checks) != 1 || !strings.Contains((*checks)[0], `"host wraith::TARGET"`) || strings.Contains((*checks)[0], "private") {
		t.Fatalf("the check was shown %v", *checks)
	}
	if a.proposal == nil || !strings.Contains(string(a.proposal.Extension.Arguments), `lab\"private`) {
		t.Fatal("the user is not asked about what would run")
	}
}

// TestAStoppedTurnAnswersACallNobodyWasAskedAbout covers a call that still waits for work on file history, and one
// whose refusal by a gate waits to be saved: private values in its words stay out of the conversation.
func TestAStoppedTurnAnswersACallNobodyWasAskedAbout(t *testing.T) {
	a, _ := approvalApp(t, "")
	a.historyWork = &historyOperation{}
	_, id := makes(a, "inspect", askedCalls["inspect"])
	a.interrupt()
	a.historyWork = nil
	a.advance()
	if m := a.Session.Messages; len(m) != 2 || m[1].Call == nil || m[1].Call.ID != id || !strings.Contains(m[1].Content, "was not run: the turn was stopped") || a.popup != nil {
		t.Fatalf("%+v", m)
	}

	a, _ = approvalApp(t, "")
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

// TestARequestIsPutToTheUserOnceFileHistoryIsFree holds the question about every kind of call until then.
func TestARequestIsPutToTheUserOnceFileHistoryIsFree(t *testing.T) {
	for name, arguments := range askedCalls {
		a, _ := approvalApp(t, "")
		a.historyWork = &historyOperation{}
		makes(a, name, arguments)
		if a.popup != nil || a.taken() == nil {
			t.Fatalf("%s did not wait", name)
		}
		a.historyWork = nil
		a.advance()
		if a.popup == nil || a.popup.Kind != "approval" {
			t.Fatalf("%s did not ask afterwards: %q", name, a.notice)
		}
	}
}

// TestARequestSaysThatItWaitsForFileHistory tells the user what to settle, also in a conversation beside the one on
// screen, where the request itself cannot be opened yet.
func TestARequestSaysThatItWaitsForFileHistory(t *testing.T) {
	for name, arguments := range askedCalls {
		for _, fails := range []string{"before", "after", "beside"} {
			a, _ := approvalApp(t, "")
			a.width, a.height = 160, 40
			how := map[bool]string{true: historyUnsaved, false: historyUnresolved}[name == "request_command"]
			a.historyWork = &historyOperation{phase: &historyPhase{}}
			if how == historyUnsaved {
				a.historyWork.command = &commandCaptureWork{}
			}
			if fails == "before" {
				a.historyWork.phase = nil
			}
			makes(a, name, arguments)
			a.historyWork.phase = nil
			if fails == "beside" {
				asking := a.conversation
				a.background = map[string]*conversation{asking.Session.ID: asking}
				a.conversation = &conversation{Session: session.New("other")}
				a.shown = a.conversation
			}
			if line, _, _ := a.workspaceNotice(a.Config.Palette(), false); !strings.Contains(line, "waiting · "+how) || strings.Contains(line, "/pending") {
				t.Fatalf("%s, %s: the status line says %q", name, fails, line)
			}
			if a.runCommand("pending"); a.notice != how {
				t.Fatalf("%s, %s: /pending says %q", name, fails, a.notice)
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

// TestACallThatCannotStartIsAnswered tells the model why under the id of the call and lets the turn go on. nobody is
// asked again, since an edit made then would pass no other gate.
func TestACallThatCannotStartIsAnswered(t *testing.T) {
	calls := maps.Clone(askedCalls)
	calls["request_command "] = `{"command":"printf alpha > made.txt","reason":"test"}`
	for name, arguments := range calls {
		a, seen := approvalApp(t, "")
		_, id := makes(a, strings.TrimSpace(name), arguments)
		a.jobs.Close()
		runWorkspace(t, a, a.approvalAction("run"), func(ctx context.Context, loop func(func() tea.Cmd)) error {
			return settled(ctx, loop, func() bool { return len(a.Session.Messages) == 3 && !a.busy })
		})
		if a.popup != nil || a.proposal != nil || a.taken() != nil || len(a.jobs.Snapshot()) != 0 || len(seen) != 1 || a.toolCalls != 0 {
			t.Fatalf("%s: popup %v, %d requests, %d counted · %q", name, a.popup, len(seen), a.toolCalls, a.notice)
		}
		if told := answersTo(a.Session, id); len(told) != 1 || !strings.Contains(told[0].Content, "the request did not start: ") {
			t.Fatalf("%s: %+v", name, a.Session.Messages)
		}
	}
}

// TestACapturedCallWhoseSettingsChangedIsAnswered lets the turn go on when a setting changes while the files of an
// approved command are read.
func TestACapturedCallWhoseSettingsChangedIsAnswered(t *testing.T) {
	a, seen := approvalApp(t, "")
	_, id := makes(a, "request_command", `{"command":"printf alpha > made.txt","reason":"test"}`)
	cmd := a.approvalAction("run")
	a.Config.Appearance.PreviewLines++
	runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		return settled(ctx, loop, func() bool { return len(seen) == 1 && !a.busy })
	})
	if told := answersTo(a.Session, id); len(told) != 1 || !strings.Contains(told[0].Content, "the settings changed") || a.agentStopped || len(a.jobs.Snapshot()) != 0 {
		t.Fatalf("%+v · %q", a.Session.Messages, a.notice)
	}
}

// TestAPolicyCannotReopenACallThatPassedItsGates answers a command that a policy rewrites after every gate decided.
func TestAPolicyCannotReopenACallThatPassedItsGates(t *testing.T) {
	a, seen := approvalApp(t, `wraith.hooks.add("before_command", function(ctx) return {command={command="printf beta",directory=ctx.command.directory,shell=ctx.command.shell,environment=ctx.command.environment,timeout=ctx.command.timeout,background=false}} end)`)
	a.gates = nil
	cmd, id := makes(a, "request_command", askedCalls["request_command"])
	runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		return settled(ctx, loop, func() bool { return a.popup != nil && a.popup.Kind == "approval" || len(seen) == 1 && !a.busy })
	})
	if told := answersTo(a.Session, id); a.popup != nil || a.proposal != nil || len(told) != 1 || !strings.Contains(told[0].Content, "a command policy changed") || len(a.jobs.Snapshot()) != 0 {
		t.Fatalf("popup %v, told %+v · %q", a.popup, told, a.notice)
	}
}

// TestAPolicyThatChangedAfterAnApprovalAsksEveryGateAgain starts nothing on an approval given under another policy.
func TestAPolicyThatChangedAfterAnApprovalAsksEveryGateAgain(t *testing.T) {
	a, _ := approvalApp(t, `
local hook = wraith.hooks.add("before_command", function(ctx) return {command=ctx.command} end)
wraith.commands.create("removehook", function() wraith.hooks.remove(hook) end)`)
	var later []func(decision, error) tea.Cmd
	a.gates = append(a.gates, gate{name: "later", decide: func(_ context.Context, _ *pendingCall, settle func(decision, error) tea.Cmd) tea.Cmd {
		later = append(later, settle)
		return nil
	}})
	cmd, _ := makes(a, "request_command", askedCalls["request_command"])
	a.Update(cmd())
	a.Update(a.approvalAction("run")())
	if len(later) != 1 {
		t.Fatalf("the gate behind the approval was asked %d times: %q", len(later), a.notice)
	}

	applyPluginEvents(t, a, a.callPlugin(a.pluginManifest.Commands[0].Callback, "", ""))
	later[0](decision{Verdict: "allow"}, nil)
	if len(a.jobs.Snapshot()) != 0 || a.popup == nil || a.popup.Kind != "approval" || a.taken() == nil {
		t.Fatalf("%d jobs, popup %v · %q", len(a.jobs.Snapshot()), a.popup, a.notice)
	}
	a.approvalAction("run")
	if len(later) != 2 || len(a.jobs.Snapshot()) != 0 {
		t.Fatalf("the gate behind the approval was asked %d times, %d jobs", len(later), len(a.jobs.Snapshot()))
	}
	later[1](decision{Verdict: "allow"}, nil)
	if len(a.jobs.Snapshot()) != 1 {
		t.Fatalf("it did not run: %q", a.notice)
	}
}
