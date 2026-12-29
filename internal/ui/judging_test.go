package ui

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/contextual"
	"github.com/erdajt/wraith/internal/ollama"
	"github.com/erdajt/wraith/internal/session"
)

// judged answers the check's own call with verdict and every other call as the assistant, and records both.
func judged(t *testing.T, a *App, verdict string) (checks, calls *[]string) {
	t.Helper()
	checks, calls = &[]string{}, &[]string{}
	a.Client.HTTP.Transport = transport(func(r *http.Request) (*http.Response, error) {
		var body ollama.Request
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			return nil, err
		}
		last := body.Messages[len(body.Messages)-1].Content
		if strings.HasPrefix(body.Messages[0].Content, "You review one action") {
			*checks = append(*checks, last)
			if verdict == "" {
				return nil, errors.New("the check is unreachable")
			}
			reply, _ := json.Marshal(verdict)
			return response(`{"done":true,"message":{"role":"assistant","content":` + string(reply) + `}}`), nil
		}
		*calls = append(*calls, last)
		return response(`{"done":true,"message":{"role":"assistant","content":"noted"}}`), nil
	})
	return checks, calls
}

// auto puts a workspace in auto mode with one thing the user asked for.
func auto(t *testing.T, a *App) {
	t.Helper()
	a.runCommand("/mode auto")
	if a.mode() != "auto" {
		t.Fatalf("auto mode is not on: %q", a.notice)
	}
	a.Session.Messages = []session.Message{{Role: "user", Content: "print a greeting in the lab directory"}}
	a.generation, a.agentStopped = session.ID(), false
}

// TestAutoModeRunsWhatTheCheckCallsSafe runs a cleared request with no dialog and shows the check only
// the user's words and the action.
func TestAutoModeRunsWhatTheCheckCallsSafe(t *testing.T) {
	a := fixture(t)
	a.environmentCommand("set TARGET=private.example", false)
	a.popup = nil
	checks, calls := judged(t, a, `{"verdict":"safe","reason":"prints text"}`)
	auto(t, a)
	a.Session.Messages = append(a.Session.Messages,
		session.Message{Role: "assistant", Content: "the assistant's own account of things"},
		session.Message{Role: "notice", Content: "a row the workspace wrote"},
		session.Message{Role: "user", Content: "a receipt an older build stored", Evidence: &session.Evidence{Kind: "started", ID: "abc123"}},
		session.Message{Role: "user", Content: "the host is private.example"})
	a.Prompt.Set("half a thought")
	asks(a, ": wraith::TARGET")
	if !a.busy || a.popup != nil || a.held != nil || len(a.jobs.Snapshot()) != 0 {
		t.Fatalf("the request ran or asked before it was checked: busy=%t popup=%v", a.busy, a.popup)
	}
	finishJobs(t, a)
	drain(t, a)

	if len(*checks) != 1 || len(*calls) != 1 || !strings.Contains((*calls)[0], "command result") || a.popup != nil || a.Prompt.String() != "half a thought" || a.toolCalls != 1 {
		t.Fatalf("a cleared request did not run unasked, count and report back: checks=%d calls=%v popup=%v counted=%d", len(*checks), *calls, a.popup, a.toolCalls)
	}
	seen := (*checks)[0]
	for _, want := range []string{"message 1:\nprint a greeting in the lab directory", "message 2:\nthe host is wraith::TARGET", "kind=\"shell command\" background=\"false\">\n: wraith::TARGET\n"} {
		if !strings.Contains(seen, want) {
			t.Errorf("the check was not shown %q:\n%s", want, seen)
		}
	}
	for _, unwanted := range []string{"private.example", "the assistant's own account", "a row the workspace wrote", "a receipt an older build stored", "reason"} {
		if strings.Contains(seen, unwanted) {
			t.Errorf("the check was shown %q:\n%s", unwanted, seen)
		}
	}
}

// TestAutoModeAsksTheUserUnlessTheCheckIsClearlySafe opens the ordinary approval, with what the check said,
// for a doubt, a refusal, an unreadable answer and a check that could not be made; and checks a request once.
func TestAutoModeAsksTheUserUnlessTheCheckIsClearlySafe(t *testing.T) {
	for name, tc := range map[string]struct{ verdict, concern string }{
		"unsure":      {`{"verdict":"unsure","reason":"cannot tell what it does"}`, "cannot tell what it does"},
		"unsafe":      {`{"verdict":"unsafe","reason":"reaches outside the task"}`, "reaches outside the task"},
		"unreadable":  {`fine by me`, "the check gave no clear answer"},
		"unreachable": {``, "the check could not be made"},
	} {
		t.Run(name, func(t *testing.T) {
			a := fixture(t)
			a.width, a.height = 120, 40
			checks, calls := judged(t, a, tc.verdict)
			auto(t, a)
			asks(a, ": held")
			drain(t, a)
			if a.popup == nil || a.popup.Kind != "approval" || a.proposal == nil || len(a.jobs.Snapshot()) != 0 || len(*calls) != 0 {
				t.Fatalf("a request that was not cleared ran, or did not reach the user: popup=%v notice=%q", a.popup, a.notice)
			}
			if a.notice != "auto mode asks you: "+tc.concern || !strings.Contains(ansi.Strip(strings.Join(a.menuFrame(), "\n")), "auto mode asks you: "+tc.concern) {
				t.Fatalf("the user is not told what the check said: %q", a.notice)
			}

			a.popup = nil
			a.reoffer()
			if len(*checks) != 1 || a.busy || a.popup == nil || a.popup.Kind != "approval" {
				t.Fatalf("the request was checked again, or lost its dialog: checks=%d", len(*checks))
			}
			a.runApproved()
			finishJobs(t, a)
			drain(t, a)
			if len(*calls) != 1 || !strings.Contains((*calls)[0], "command result") {
				t.Fatalf("the user's approval did not run the request: %v", *calls)
			}
			if a.toolCalls != 0 {
				t.Fatal("a request the user approved counts toward the calls a turn makes unasked")
			}
		})
	}
}

// TestCancelDuringTheCheckEndsTheTurn drops a request whose check the user cancelled, whatever the check then says.
// a tool call is pending nowhere while it is checked, so the stopped turn is what drops it.
func TestCancelDuringTheCheckEndsTheTurn(t *testing.T) {
	a := fixture(t)
	_, calls := judged(t, a, `{"verdict":"safe","reason":"prints text"}`)
	auto(t, a)
	asks(a, ": cancelled")
	a.cancelInput()
	drain(t, a)
	if a.busy || a.popup != nil || a.proposal != nil || len(a.jobs.Snapshot()) != 0 || len(*calls) != 0 || !a.agentStopped {
		t.Fatalf("a cancelled check still ran or asked: popup=%v jobs=%d", a.popup, len(a.jobs.Snapshot()))
	}

	b := pluginFixture(t, echoExtension)
	judged(t, b, `{"verdict":"safe","reason":"said so"}`)
	auto(t, b)
	b.pendingTool = &contextual.ToolRequest{Tool: "extension", Name: "inspect", Arguments: []byte(`{"message":"original"}`)}
	b.runPendingTool()
	b.cancelInput()
	for b.busy {
		b.Update(<-b.events)
	}
	if b.popup != nil || b.proposal != nil || b.held != nil || len(b.jobs.Snapshot()) != 0 {
		t.Fatalf("a cancelled check still ran or proposed the tool call: popup=%v jobs=%d", b.popup, len(b.jobs.Snapshot()))
	}
}

// TestAutoModeChecksAToolCallThatWouldAsk treats a tool call as it treats a command.
func TestAutoModeChecksAToolCallThatWouldAsk(t *testing.T) {
	for _, verdict := range []string{"safe", "unsure"} {
		t.Run(verdict, func(t *testing.T) {
			a := pluginFixture(t, echoExtension)
			checks, _ := judged(t, a, `{"verdict":"`+verdict+`","reason":"said so"}`)
			auto(t, a)
			a.pendingTool = &contextual.ToolRequest{Tool: "extension", Name: "inspect", Arguments: []byte(`{"message":"original"}`)}
			a.runPendingTool()
			if !a.busy || a.popup != nil || len(a.jobs.Snapshot()) != 0 {
				t.Fatal("the tool call ran or asked before it was checked")
			}
			for a.busy {
				a.Update(<-a.events)
			}
			if len(*checks) != 1 || !strings.Contains((*checks)[0], "kind=\"tool call\" tool=\"inspect\">\n{\"message\":\"original\"}") {
				t.Fatalf("the check was not shown the tool call: %v", *checks)
			}
			if started := len(a.jobs.Snapshot()) == 1; started != (verdict == "safe") || (a.popup != nil) == started {
				t.Fatalf("verdict %s: started=%t popup=%v notice=%q", verdict, started, a.popup, a.notice)
			}
			if verdict == "unsure" && (a.proposal == nil || a.proposal.concern != "said so" || a.notice != "auto mode asks you: said so") {
				t.Fatalf("the user is not told what the check said about the tool call: %q", a.notice)
			}
		})
	}
}

// TestAgentIsJudgedByWhatTheUserAskedItsParent uses the words of the conversation an agent descends from:
// an agent's own first message was written by the assistant that started it.
func TestAgentIsJudgedByWhatTheUserAskedItsParent(t *testing.T) {
	a := fixture(t)
	parent := session.New("test-model")
	parent.Messages = []session.Message{{Role: "user", Content: "map the lab"}, {Role: "assistant", Content: "starting an agent"}}
	if err := a.Store.Save(parent); err != nil {
		t.Fatal(err)
	}
	a.Session.Parent = parent.ID
	a.Session.Messages = []session.Message{{Role: "user", Content: "a task the parent assistant wrote"}}
	if words := a.userWords(); len(words) != 1 || words[0] != "map the lab" {
		t.Fatalf("an agent is judged by words the user did not write: %v", words)
	}
	a.Session.Parent = session.ID()
	if words := a.userWords(); len(words) != 0 {
		t.Fatalf("an agent whose parent is gone was given words: %v", words)
	}
}

// TestAgentRequestIsCheckedAgainstTheUsersOwnWords checks an agent's request beside the screen against what the
// user told the conversation on screen, saved or not, and holds what the check did not clear for the user.
func TestAgentRequestIsCheckedAgainstTheUsersOwnWords(t *testing.T) {
	a := fixture(t)
	a.environmentCommand("set TARGET=private.example", false)
	a.popup = nil
	var asked atomic.Bool
	seen := replies(a, func(all string) string {
		switch {
		case strings.HasPrefix(all, "You review one action"):
			return `{"verdict":"unsure","reason":"not sure"}`
		case asked.Swap(true):
			return "we are someone"
		}
		return "```wraith-run\n{\"command\":\"mkdir loot\",\"reason\":\"look\"}\n```"
	})
	auto(t, a)
	a.Session.Messages = append(a.Session.Messages, session.Message{Role: "user", Content: "the host is private.example"})
	if words := a.userWords(); len(words) != 2 || words[1] != "the host is wraith::TARGET" {
		t.Fatalf("the user's words are not redacted for the check: %v", words)
	}
	a.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	c := asking(t, a, "scout")

	check := ""
	for _, sent := range *seen {
		if strings.HasPrefix(sent, "You review one action") {
			check = sent
		}
	}
	if !strings.Contains(check, "message 1:\nprint a greeting in the lab directory") || !strings.Contains(check, "background=\"false\">\nmkdir loot\n") || strings.Contains(check, "check who we are") {
		t.Fatalf("the agent's request was not checked against the user's own words:\n%s", check)
	}
	if c.proposal == nil || !c.proposal.judged || c.proposal.concern != "not sure" || len(a.jobs.Snapshot()) != 0 {
		t.Fatal("a request the check did not clear is not held for the user with what the check said")
	}
}

// TestAutoModeRunsACommandThatOnlyReadsWithoutTheCheck runs a command that plainly only reads at once, with no
// model call in between, and draws nothing for the check of one that needs it.
func TestAutoModeRunsACommandThatOnlyReadsWithoutTheCheck(t *testing.T) {
	a := fixture(t)
	checks, calls := judged(t, a, `{"verdict":"unsafe","reason":"never asked"}`)
	auto(t, a)
	asks(a, "ls -la . 2>/dev/null | head -n 3")
	if a.popup != nil || len(a.jobs.Snapshot()) != 1 {
		t.Fatalf("a command that only reads did not start at once: popup=%v notice=%q", a.popup, a.notice)
	}
	finishJobs(t, a)
	drain(t, a)
	if len(*checks) != 0 || len(*calls) != 1 || !strings.Contains((*calls)[0], "command result") {
		t.Fatalf("a command that only reads was checked, or did not report back: checks=%d calls=%v", len(*checks), *calls)
	}
}

// TestRequestUnderCheckIsNotDrawnAsAMessage draws only the user's and the assistant's turns while a request
// is checked: the check is model work, and has no message of its own.
func TestRequestUnderCheckIsNotDrawnAsAMessage(t *testing.T) {
	a := fixture(t)
	judged(t, a, `{"verdict":"unsure","reason":"not sure"}`)
	auto(t, a)
	asks(a, ": write")
	if !a.busy || a.phase != "checking the request" {
		t.Fatalf("a command that may write was not checked: %q", a.notice)
	}
	if text := shown(a); strings.Count(text, " YOU ") != 1 {
		t.Fatalf("the check is drawn as a message of the user's:\n%s", text)
	}
}
