package ui

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/editor"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/runner"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/terminal"
)

// asks delivers a finished reply in which the assistant requests a command.
func asks(a *App, command string) {
	a.busy = true
	a.receive(streamMsg{Final: true, Chunk: ollama.Response{Done: true, Message: session.Message{Role: "assistant", Content: "```wraith-run\n{\"command\":\"" + command + "\",\"reason\":\"test\"}\n```"}}})
}

// live puts the workspace into one kind of live input and returns how to end it.
func live(a *App, kind string) func() {
	switch kind {
	case "draft":
		a.Prompt.Set("half a thought")
		a.Prompt.Mode = "normal"
		return func() { a.Prompt.Set("") }
	case "command line":
		a.commandMode = true
		return func() { a.commandMode = false }
	case "search":
		a.searchMode = true
		return func() { a.searchMode = false }
	case "key sequence":
		a.keyPending = []tea.KeyMsg{{Type: tea.KeyRunes, Runes: []rune{'g'}}}
		return func() { a.keyPending = nil }
	case "shell pane":
		if a.shells["buffer:test:scratch"] == nil {
			shellFixture(a, "scratch", terminal.NewScreen(20, 6, 0))
		}
		a.focusWindow(a.surfaceWindows["window:test:scratch"])
		return func() { a.focus = "prompt" }
	case "open menu":
		a.popup = &menu{Kind: "settings", Title: "settings"}
		return func() { a.popup = nil }
	default:
		a.lastKey = time.Now()
		return func() { a.lastKey = time.Now().Add(-2 * time.Second) }
	}
}

var liveKinds = []string{"draft", "command line", "search", "key sequence", "shell pane", "open menu", "recent key"}

// TestApprovalWaitsWhileInputIsLive never opens a dialog under keys meant for something else.
func TestApprovalWaitsWhileInputIsLive(t *testing.T) {
	for _, kind := range liveKinds {
		t.Run(kind, func(t *testing.T) {
			a := fixture(t)
			a.generation, a.agentStopped = session.ID(), false
			end := live(a, kind)
			before := a.popup
			asks(a, "id")

			if a.popup != before || a.held == nil || a.proposal == nil || a.proposal.prepared || a.policyCancel != nil {
				t.Fatal("a request opened, or began its checks, over live input")
			}
			if kind != "open menu" && !strings.Contains(a.View(), "command approval waiting") {
				t.Fatal("a held request is not announced")
			}
			a.Update(tick(time.Now()))
			if a.popup != before || a.held == nil {
				t.Fatal("the tick opened a request over live input")
			}

			end()
			a.Update(tick(time.Now()))
			if a.popup == nil || a.popup.Kind != "approval" || a.held != nil || strings.Contains(a.View(), "approval waiting") {
				t.Fatalf("the held request did not open once input was free: %q", a.notice)
			}
		})
	}
}

// TestRequestOpensAtOnceWhenInputIsFree keeps the ordinary case immediate.
func TestRequestOpensAtOnceWhenInputIsFree(t *testing.T) {
	a := fixture(t)
	a.generation, a.agentStopped = session.ID(), false
	asks(a, "id")
	if a.popup == nil || a.popup.Kind != "approval" || a.held != nil {
		t.Fatal("approval did not open with free input")
	}
}

// TestHeldRequestOpensOnDemandBesideADraft lets the user answer without giving up what they typed.
func TestHeldRequestOpensOnDemandBesideADraft(t *testing.T) {
	a := fixture(t)
	a.generation, a.agentStopped = session.ID(), false
	if a.runCommand("/pending"); !strings.Contains(a.notice, "nothing is waiting") {
		t.Fatalf("empty review: %q", a.notice)
	}
	a.Prompt.Set("half a thought")
	asks(a, "id")
	a.runCommand("/pending")
	if a.popup == nil || a.popup.Kind != "approval" || a.held != nil || a.Prompt.String() != "half a thought" {
		t.Fatal("the held request did not open on demand, or the draft changed")
	}
}

// TestHeldRequestIsDroppedWithItsWork never keeps the turn waiting for a question about work that no longer exists.
func TestHeldRequestIsDroppedWithItsWork(t *testing.T) {
	for _, action := range []string{"submit", "cancel", "clear", "resume", "fork"} {
		t.Run(action, func(t *testing.T) {
			a := fixture(t)
			requests(a)
			a.Session.Messages = []session.Message{{Role: "user", Content: "earlier"}}
			other := session.New(a.Config.Model)
			other.Directory, other.Provider = a.Directory, a.Config.Provider
			if err := a.Store.Save(other); err != nil {
				t.Fatal(err)
			}
			a.generation, a.agentStopped = session.ID(), false
			a.Prompt.Set("something else")
			asks(a, "id")
			a.pendingAgent = true
			if a.held == nil {
				t.Fatal("request was not held")
			}

			switch action {
			case "submit":
				a.submit()
				admitted(t, a, a.conversation)
			case "cancel":
				a.cancelInput()
			case "clear":
				a.sessionCommand("clear", "")
			case "resume":
				a.resume(other.ID)
			case "fork":
				confirmDraftFork(t, a, 0)
			}
			if a.held != nil || a.proposal != nil || strings.Contains(a.View(), "approval waiting") {
				t.Fatalf("%s left a request waiting for work that is gone", action)
			}
			if action == "submit" && a.pendingAgent {
				t.Fatal("a superseded question still owes its call")
			}
			drain(t, a)
		})
	}
}

// TestApprovalAfterCompactionWaitsForFreeInput covers a request that outlived a compaction the user typed through.
func TestApprovalAfterCompactionWaitsForFreeInput(t *testing.T) {
	a := fixture(t)
	a.generation, a.agentStopped = session.ID(), false
	a.proposal = &proposal{Command: "id", Continue: true}
	a.Prompt.Set("typed during compaction")
	a.finishCompact(compactMsg{Session: a.Session.Clone()})
	if a.popup != nil || a.held == nil {
		t.Fatal("approval opened over a draft when compaction finished")
	}
	a.openHeld(true)
	if a.popup == nil || a.popup.Kind != "approval" {
		t.Fatal("held approval did not open")
	}
}

// TestHeldCompactionQuestionKeepsItsCall asks before continuing and still continues when the answer is yes.
func TestHeldCompactionQuestionKeepsItsCall(t *testing.T) {
	a := fixture(t)
	seen := requests(a)
	a.Config.Compact.Mode = "ask"
	a.generation, a.agentStopped = session.ID(), false
	a.Session.Messages = []session.Message{{Role: "user", Content: strings.Repeat("evidence ", 400)}}
	a.Config.Context = a.Config.ReplyLimit + 300
	a.Prompt.Set("typing")
	a.owe()
	a.deliverRuns()
	a.deliverRuns()
	if len(*seen) != 0 || a.held == nil || !a.pendingAgent || a.popup != nil {
		t.Fatalf("an overflowing call did not wait to ask: held=%t owed call=%t", a.held != nil, a.pendingAgent)
	}
	a.openHeld(true)
	if a.popup == nil || a.popup.Kind != "overflow" || !a.pendingAgent {
		t.Fatal("the compaction question lost the call it was asked for")
	}
}

// TestModelCallStartsBesideLiveInput proves a notification does not wait for the user, and takes nothing from them.
func TestModelCallStartsBesideLiveInput(t *testing.T) {
	for _, kind := range []string{"draft", "shell pane"} {
		t.Run(kind, func(t *testing.T) {
			a := fixture(t)
			seen := requests(a)
			a.Config.Execution.AutoShare = "on"
			screen := terminal.NewScreen(40, 4, 50)
			screen.Feed([]byte("half typed command"))
			shellFixture(a, "scratch", screen)
			a.focus = "prompt"
			a.generation, a.agentStopped = session.ID(), false
			live(a, kind)
			draft, focus := *a.Prompt, a.focus
			r := runner.Record{ID: session.ID(), Session: a.Session.ID, Generation: a.generation, Agent: true, ShareOutput: true, Command: "id", Status: "completed", Output: "uid=1000\n", Finished: time.Now()}
			a.pendingRuns[r.ID] = r
			a.syncJobs()
			drain(t, a)

			if len(*seen) != 1 || len(a.Session.DeliveredRuns) != 1 {
				t.Fatalf("the notification waited for the user: %d calls", len(*seen))
			}
			if a.Prompt.String() != draft.String() || a.Prompt.Pos != draft.Pos || a.Prompt.Mode != draft.Mode || a.focus != focus || a.popup != nil {
				t.Fatal("the call disturbed the user's input")
			}
			shared := false
			for _, message := range a.Session.Messages {
				shared = shared || strings.Contains(message.Content, "half typed command")
			}
			if shared != (kind == "draft") {
				t.Fatalf("shell pane snapshot shared=%t while the user was in %s", shared, kind)
			}
		})
	}
}

// TestNoModelCallWhileARequestIsHeld keeps the turn where it is until the user has answered.
func TestNoModelCallWhileARequestIsHeld(t *testing.T) {
	a := fixture(t)
	seen := requests(a)
	a.generation, a.agentStopped = session.ID(), false
	a.Prompt.Set("half a thought")
	asks(a, "id")
	r := runner.Record{ID: session.ID(), Session: a.Session.ID, Generation: a.generation, Agent: true, ShareOutput: true, Command: "make", Status: "completed", Finished: time.Now()}
	a.Session.Messages = append(a.Session.Messages, session.Evidence{ID: r.ID, Kind: "started", Command: "make"}.Message())
	a.pendingRuns[r.ID] = r
	a.syncJobs()
	drain(t, a)
	if len(*seen) != 0 || len(a.Session.DeliveredRuns) != 1 || a.held == nil {
		t.Fatalf("a call started past a held request, or its notice was not stored: %d calls", len(*seen))
	}
}

// TestCompactionQuestionIsHeldAndTheApprovalFollowsIt keeps the order of the two questions a reply can raise.
func TestCompactionQuestionIsHeldAndTheApprovalFollowsIt(t *testing.T) {
	a := fixture(t)
	a.generation, a.agentStopped = session.ID(), false
	a.Config.Compact.Mode, a.Config.Compact.Threshold = "ask", 0
	a.Prompt.Set("half a thought")
	asks(a, "id")
	if a.popup != nil || a.held == nil || a.held.label != "compaction" || a.proposal == nil {
		t.Fatal("compaction question was not held first")
	}
	a.Prompt.Set("")
	a.Update(tick(time.Now()))
	if a.popup == nil || a.popup.Kind != "compact" {
		t.Fatal("compaction question did not open")
	}
	a.lastKey = time.Now()
	a.declineCompact()
	if a.popup != nil || a.held == nil || a.held.label != "command approval" {
		t.Fatal("the approval opened under the key that answered the compaction question")
	}
	a.lastKey = time.Now().Add(-2 * time.Second)
	a.Update(tick(time.Now()))
	if a.popup == nil || a.popup.Kind != "approval" {
		t.Fatal("the approval did not follow the compaction answer")
	}
}

// TestQueuedPromptIsSentBesideADraftTypedSince completes the queue: sending never waits for, or touches, the next draft.
func TestQueuedPromptIsSentBesideADraftTypedSince(t *testing.T) {
	a := fixture(t)
	seen := requests(a)
	a.busy = true
	queue(t, a, "first thought")
	a.busy = false
	a.Prompt.Set("typed since")
	draft := *a.Prompt
	a.syncJobs()
	drain(t, a)
	if len(*seen) != 1 || len(a.queued) != 0 || a.Prompt.String() != draft.String() || a.Prompt.Pos != draft.Pos || a.Prompt.Mode != draft.Mode {
		t.Fatalf("queue waited for, or disturbed, the next draft: %d calls", len(*seen))
	}
}

// TestRequestKeepsItsDialogWhenItsEditOrCompactionComesToNothing never leaves a request pending with nothing
// on screen: the dialog returns, and the status line still says what happened.
func TestRequestKeepsItsDialogWhenItsEditOrCompactionComesToNothing(t *testing.T) {
	for _, route := range []string{"editor closed", "edit unusable", "compaction failed"} {
		t.Run(route, func(t *testing.T) {
			a := fixture(t)
			a.generation, a.agentStopped = session.ID(), false
			a.approve(proposal{Command: "printf original", Language: "sh", Source: "model", Continue: true})
			if a.popup == nil || a.popup.Kind != "approval" {
				t.Fatal("no approval to start from")
			}
			a.popup = nil
			want := ""
			switch route {
			case "compaction failed":
				a.finishCompact(compactMsg{Err: context.Canceled})
				want = "compaction stopped"
			default:
				file, err := editor.Prepare(a.Paths.Cache, ".sh", a.proposal.Resolved)
				if err != nil {
					t.Fatal(err)
				}
				want = "editor closed without saving"
				if route == "edit unusable" {
					if err = os.WriteFile(file.Path, []byte("  \n"), 0600); err != nil {
						t.Fatal(err)
					}
					want = "edited command is empty"
				}
				a.editing = true
				a.finishEdit(editedMsg{Kind: "run", Language: "sh", File: file})
			}
			if a.popup == nil || a.popup.Kind != "approval" || a.proposal == nil || a.proposal.Command != "printf original" {
				t.Fatalf("the request lost its dialog: popup=%v proposal=%v notice=%q", a.popup, a.proposal, a.notice)
			}
			if !strings.Contains(a.notice, want) {
				t.Fatalf("the status line lost its reason: %q", a.notice)
			}
		})
	}
}

// TestBlockThatCannotBePreparedLeavesNothingPending keeps a failed manual run from blocking later commands.
func TestBlockThatCannotBePreparedLeavesNothingPending(t *testing.T) {
	a := fixture(t)
	a.Config.Execution.CommandTimeout = "soon"
	a.proposal = &proposal{Command: "printf x", Source: "block"}
	a.runApproved()
	if a.proposal != nil || a.notice == "" {
		t.Fatalf("a block that could not be prepared stayed pending: %+v notice=%q", a.proposal, a.notice)
	}
}

// TestBlockRunOverAHeldRequestTellsTheModel records that the user's own command took the request's place.
func TestBlockRunOverAHeldRequestTellsTheModel(t *testing.T) {
	a := fixture(t)
	a.generation, a.agentStopped = session.ID(), false
	a.Prompt.Set("half a thought")
	asks(a, "id")
	if a.held == nil || a.proposal == nil {
		t.Fatal("no held request to start from")
	}
	a.selectedBlock = editor.Block{Language: "sh", Text: "printf mine"}
	a.blockAction("run")
	said := false
	for _, m := range a.Session.Messages {
		said = said || m.Notice() && strings.Contains(m.Content, "the user ran a command of their own")
	}
	if !said || a.held != nil || a.proposal != nil && a.proposal.Continue {
		t.Fatalf("the replaced request vanished without a word: held=%v proposal=%+v", a.held, a.proposal)
	}
	finishJobs(t, a)
}

// TestBlocksModeKeepsARequestedCommandInTheConversationUntilTheUserOpensIt opens no approval by itself for a
// command the assistant asks for: the request waits as a row, and /pending opens its approval.
func TestBlocksModeKeepsARequestedCommandInTheConversationUntilTheUserOpensIt(t *testing.T) {
	a := fixture(t)
	a.width, a.height = 120, 40
	a.Config.Execution.Mode = "blocks"
	a.receive(streamMsg{Final: true, Chunk: ollama.Response{Done: true, Message: session.Message{Role: "assistant", Content: "```wraith-run\n{\"title\":\"print a letter\",\"command\":\"printf x\",\"reason\":\"test\"}\n```"}}})
	a.openHeld(false)
	lines := a.transcript(a.chatWidth())
	if a.proposal == nil || a.popup != nil || a.busy || !a.quiet() || lines[len(lines)-1].Section != "waiting" || a.waits != "print a letter" {
		t.Fatalf("the request does not wait as a row: popup %v, waits %q", a.popup, a.waits)
	}
	a.runCommand("pending")
	if a.popup == nil || a.popup.Kind != "approval" || a.quiet() {
		t.Fatal("/pending did not open the approval of the request that waited")
	}
}
