package ui

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/session"
)

const gatedTools = inlineTools + `
wraith.tools.register("work",{
 description="work beside the conversation",approval="none",
 parameters={type="object",additionalProperties=false,required={"key"},properties={key={type="string"}}},
 run=function(ctx) wraith.invocation.finish(ctx.invocation.id,"worked on "..ctx.data.arguments.key) end
})`

// gatedCalls is one call of every kind the assistant can make.
var gatedCalls = map[string]string{"lookup": `{"key":"alpha"}`, "work": `{"key":"alpha"}`, "request_command": `{"command":"printf alpha","reason":"test"}`}

// gatedApp is a conversation in the middle of a turn, with the model answering every request with plain text.
func gatedApp(t *testing.T, gates ...gate) (*App, <-chan string) {
	t.Helper()
	a := pluginFixture(t, gatedTools)
	a.Config.Execution.Mode = "manual"
	a.gates = append(gates, a.gates...)
	seen := modelCalls(a, func(string) string { return "noted" })
	a.generation, a.agentStopped = session.ID(), false
	return a, seen
}

// makes delivers a finished answer that makes one call and returns the id the call was saved with.
func makes(a *App, name, arguments string) (tea.Cmd, string) {
	answer := said("looking")
	answer.Calls = []session.Call{{Name: name, Arguments: json.RawMessage(arguments)}}
	cmd := a.receive(streamMsg{Serial: a.streamSerial, Final: true, Chunk: answer})
	for _, m := range a.Session.Messages {
		if m.Role == "assistant" && m.Call != nil {
			return cmd, m.Call.ID
		}
	}
	return cmd, ""
}

// says is a gate that answers at once, and counts how often it was asked.
func says(name string, asked *int, answer func(*pendingCall) (decision, error)) gate {
	return gate{name: name, decide: func(_ context.Context, call *pendingCall, settle func(decision, error) tea.Cmd) tea.Cmd {
		*asked++
		return settle(answer(call))
	}}
}

// TestACallRunsOnlyWhenEveryGateAllowsIt refuses every kind of call when a gate denies it, fails or answers
// nothing valid, tells the model why under the id of the call, and does not ask the gates behind it.
func TestACallRunsOnlyWhenEveryGateAllowsIt(t *testing.T) {
	for name, arguments := range gatedCalls {
		for why, answer := range map[string]struct {
			decision
			error
			told string
		}{
			"denied":  {decision{Verdict: "deny", Text: "not on a friday"}, nil, "not on a friday"},
			"failed":  {decision{Verdict: "allow"}, errors.New("the gate broke"), "the first check failed: the gate broke"},
			"empty":   {decision{}, nil, "the first check gave no valid answer"},
			"unknown": {decision{Verdict: "maybe"}, nil, "the first check gave no valid answer"},
			"no json": {decision{Verdict: "replace", Arguments: json.RawMessage(`{"key"`)}, nil, "the first check gave no valid answer"},
		} {
			t.Run(name+" "+why, func(t *testing.T) {
				first, second := 0, 0
				a, seen := gatedApp(t,
					says("first", &first, func(*pendingCall) (decision, error) { return answer.decision, answer.error }),
					says("second", &second, func(*pendingCall) (decision, error) { return decision{Verdict: "allow"}, nil }))
				cmd, id := makes(a, name, arguments)
				runWorkspace(t, a, cmd, func(ctx context.Context, _ func(func() tea.Cmd)) error { return sent(ctx, seen, answer.told) })

				told := a.Session.Messages[1]
				if first != 1 || second != 0 || a.agentStopped || a.proposal != nil || a.popup != nil || len(a.jobs.Snapshot()) != 0 || len(answers(a)) != 0 {
					t.Fatalf("a call that was refused went on: first asked %d, second asked %d, %q", first, second, a.notice)
				}
				if told.Call == nil || told.Call.ID != id || told.Role != "notice" || a.toolCalls != 1 {
					t.Fatalf("the refusal does not answer the call: %+v, %d counted", told, a.toolCalls)
				}
			})
		}
	}
}

// TestAGateLetsACallThrough runs every kind of call as it does with no gate, once all gates allowed it.
func TestAGateLetsACallThrough(t *testing.T) {
	for name, arguments := range gatedCalls {
		first, second := 0, 0
		allow := func(*pendingCall) (decision, error) { return decision{Verdict: "allow"}, nil }
		a, seen := gatedApp(t, says("first", &first, allow), says("second", &second, allow))
		cmd, _ := makes(a, name, arguments)
		if first != 1 || second != 1 {
			t.Fatalf("%s: the gates were asked %d and %d times", name, first, second)
		}
		if name == "request_command" {
			if a.proposal == nil || a.proposal.Command != "printf alpha" || a.popup == nil {
				t.Fatalf("the command did not reach its approval: %q", a.notice)
			}
			continue
		}
		want := map[string]string{"lookup": "value of alpha", "work": "worked on alpha"}[name]
		runWorkspace(t, a, cmd, func(ctx context.Context, _ func(func() tea.Cmd)) error { return sent(ctx, seen, want) })
	}
}

// TestAGateThatStopsEndsTheTurn answers the call, drops the calls behind it and asks the model nothing.
func TestAGateThatStopsEndsTheTurn(t *testing.T) {
	asked := 0
	a, seen := gatedApp(t, says("first", &asked, func(*pendingCall) (decision, error) {
		return decision{Verdict: "stop", Text: "that is enough", Shown: "stopped by a check"}, nil
	}))
	answer := said("looking")
	answer.Calls = []session.Call{{Name: "lookup", Arguments: json.RawMessage(`{"key":"a"}`)}, {Name: "lookup", Arguments: json.RawMessage(`{"key":"b"}`)}}
	a.receive(streamMsg{Serial: a.streamSerial, Final: true, Chunk: answer})

	m := a.Session.Messages
	if len(m) != 3 || m[1].Call == nil || m[1].Call.ID != m[0].Call.ID || m[1].Content != "that is enough" || m[1].Shown != "stopped by a check" || m[2].Call != nil || !strings.Contains(m[2].Content, "1 more of the requests") {
		t.Fatalf("the turn does not end with its answers: %+v", m)
	}
	if asked != 1 || !a.agentStopped || len(a.calls) != 0 || a.busy || len(seen) != 0 {
		t.Fatalf("the turn went on: asked %d, %d calls left, busy %t", asked, len(a.calls), a.busy)
	}
}

// TestReplacedArgumentsPassEveryGateAgain runs only arguments all gates saw, and gives up on gates that never agree.
func TestReplacedArgumentsPassEveryGateAgain(t *testing.T) {
	var saw []string
	first, second := 0, 0
	a, seen := gatedApp(t,
		says("first", &first, func(call *pendingCall) (decision, error) {
			if call.gating.restarts != 0 {
				t.Error("changed arguments count as a changed check")
			}
			saw = append(saw, string(call.Arguments))
			return decision{Verdict: "allow"}, nil
		}),
		says("second", &second, func(call *pendingCall) (decision, error) {
			if string(call.Arguments) == `{"key":"beta"}` {
				return decision{Verdict: "allow"}, nil
			}
			return decision{Verdict: "replace", Arguments: json.RawMessage(`{"key":"beta"}`)}, nil
		}))
	cmd, _ := makes(a, "lookup", `{"key":"alpha"}`)
	runWorkspace(t, a, cmd, func(ctx context.Context, _ func(func() tea.Cmd)) error { return sent(ctx, seen, "value of beta") })
	if strings.Join(saw, " ") != `{"key":"alpha"} {"key":"beta"}` || second != 2 {
		t.Fatalf("the gates saw %v, the second was asked %d times", saw, second)
	}

	asked := 0
	a, seen = gatedApp(t, says("restless", &asked, func(call *pendingCall) (decision, error) {
		return decision{Verdict: "replace", Arguments: call.Arguments}, nil
	}))
	cmd, _ = makes(a, "lookup", `{"key":"alpha"}`)
	runWorkspace(t, a, cmd, func(ctx context.Context, _ func(func() tea.Cmd)) error {
		return sent(ctx, seen, "its arguments were changed too often")
	})
	if asked != gateRounds || len(answers(a)) != 0 {
		t.Fatalf("asked %d times, %d replies", asked, len(answers(a)))
	}
}

// waits is a gate that keeps its question open until the test answers it.
type waits struct {
	asked  int
	ctx    context.Context
	call   string
	settle func(decision, error) tea.Cmd
}

func (w *waits) gate() gate {
	return gate{name: "slow", decide: func(ctx context.Context, call *pendingCall, settle func(decision, error) tea.Cmd) tea.Cmd {
		w.asked++
		w.ctx, w.settle, w.call = ctx, settle, string(call.prepared.arguments)
		return nil
	}}
}

// TestAQuestionOfAGateEndsWithItsCall withdraws the question when the user stops the turn, starts something else or
// quits, and takes no answer that comes after.
func TestAQuestionOfAGateEndsWithItsCall(t *testing.T) {
	for name, end := range map[string]func(*App){
		"stopped": func(a *App) { a.interrupt() },
		"cleared": func(a *App) { a.sessionCommand("clear", "") },
		"closed":  func(a *App) { a.Close() },
	} {
		var w waits
		a, seen := gatedApp(t, w.gate())
		makes(a, "work", `{"key":"alpha"}`)
		a.advance()
		if w.asked != 1 || a.taken() == nil || w.ctx.Err() != nil {
			t.Fatalf("%s: the call does not wait for its gate: asked %d", name, w.asked)
		}
		late := w.settle
		end(a)
		if w.ctx.Err() == nil {
			t.Fatalf("%s: the question is still open", name)
		}
		late(decision{Verdict: "allow"}, nil)
		if len(a.jobs.Snapshot()) != 0 || len(seen) != 0 {
			t.Fatalf("%s: a late answer started the call", name)
		}
	}
}

// TestAGateIsAskedAgainWhenPrivateValuesChange runs a call only with the values its gates were asked with, whether
// the change is noticed before the answer or by it.
func TestAGateIsAskedAgainWhenPrivateValuesChange(t *testing.T) {
	for _, noticed := range []bool{true, false} {
		var w waits
		a, seen := gatedApp(t, w.gate())
		a.environmentCommand("set TARGET=first.example", false)
		a.popup = nil
		makes(a, "lookup", `{"key":"wraith::TARGET"}`)
		before, early := w.ctx, w.settle
		if w.call != `{"key":"first.example"}` {
			t.Fatalf("the gate was asked about %s", w.call)
		}

		a.environmentCommand("set TARGET=second.example", false)
		a.popup = nil
		if noticed {
			a.advance()
		}
		early(decision{Verdict: "allow"}, nil)
		if w.asked != 2 || before.Err() == nil || w.ctx.Err() != nil || w.call != `{"key":"second.example"}` || a.made() != nil {
			t.Fatalf("the call went on with other values than it was allowed with: asked %d about %s", w.asked, w.call)
		}
		runWorkspace(t, a, w.settle(decision{Verdict: "allow"}, nil), func(ctx context.Context, _ func(func() tea.Cmd)) error {
			return sent(ctx, seen, "value of wraith::TARGET")
		})
	}
}

// TestARefusalWaitsUntilTheConversationIsFree holds a late refusal back while something else has the conversation,
// then answers the call with it once.
func TestARefusalWaitsUntilTheConversationIsFree(t *testing.T) {
	for name, hold := range map[string]func(*App) func(){
		"compaction": func(a *App) func() {
			a.busy, a.compacting = true, true
			return func() { a.busy, a.compacting = false, false }
		},
		"menu": func(a *App) func() {
			a.popup = &menu{Kind: "help", Title: "help"}
			return func() { a.popup = nil }
		},
		"selection": func(a *App) func() {
			a.visualMode = "v"
			return func() { a.visualMode = "" }
		},
		"file history": func(a *App) func() {
			a.historyWork = &historyOperation{}
			return func() { a.historyWork = nil }
		},
		"prompt": func(a *App) func() {
			a.admission = &promptAdmission{session: a.Session.ID, directAt: -1, failed: true}
			return func() { a.admission = nil }
		},
	} {
		for verdict, requests := range map[string]int{"deny": 1, "stop": 0} {
			var w waits
			a, seen := gatedApp(t, w.gate())
			makes(a, "request_command", gatedCalls["request_command"])
			free := hold(a)
			popup := a.popup
			w.settle(decision{Verdict: verdict, Text: "not now"}, nil)
			if len(a.Session.Messages) != 1 || a.popup != popup || a.taken() == nil || len(seen) != 0 {
				t.Fatalf("%s %s: the refusal did not wait: %+v", name, verdict, a.Session.Messages)
			}
			free()
			a.runCall()
			drain(t, a)
			told := 0
			for _, m := range a.Session.Messages {
				if m.Content == "not now" {
					told++
				}
			}
			if told != 1 || a.taken() != nil || len(seen) != requests || w.asked != 1 {
				t.Fatalf("%s %s: told %d times, %d requests", name, verdict, told, len(seen))
			}
		}
	}
}

// TestAPromptWaitsWhileACheckDecides on the call before it, and is sent with what became of that, or as a turn of its own
// when the check ends the turn.
func TestAPromptWaitsWhileACheckDecides(t *testing.T) {
	for verdict, became := range map[string]string{"allow": "worked on alpha", "deny": "not today", "stop": "not today"} {
		var w waits
		a, seen := gatedApp(t, w.gate())
		cmd, id := makes(a, "work", gatedCalls["work"])
		runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
			loop(func() tea.Cmd {
				a.Prompt.Set("and then this")
				cmd := a.submit()
				if a.taken() == nil || len(a.queued) != 1 || len(a.Session.Messages) != 1 {
					t.Errorf("%s: the prompt did not wait: queued %q, %+v", verdict, a.queued, a.Session.Messages)
				}
				return tea.Batch(cmd, w.settle(decision{Verdict: verdict, Text: "not today"}, nil))
			})
			if err := sent(ctx, seen, "and then this"); err != nil {
				return err
			}
			return settled(ctx, loop, func() bool { return !a.busy && len(holding(a.Session, "noted")) == 1 })
		})
		if told := answersTo(a.Session, id); len(told) != 1 || !strings.Contains(told[0].Content, became) || w.asked != 1 {
			t.Fatalf("%s: asked %d times: %+v", verdict, w.asked, told)
		}
	}
}

// TestACommandWaitsForACompactionAfterItsGate does not offer a command its gate let through while another
// operation has the conversation.
func TestACommandWaitsForACompactionAfterItsGate(t *testing.T) {
	var w waits
	a, _ := gatedApp(t, w.gate())
	makes(a, "request_command", gatedCalls["request_command"])
	a.busy = true
	w.settle(decision{Verdict: "allow"}, nil)
	if a.proposal != nil || a.popup != nil || a.taken() == nil {
		t.Fatal("the command was offered beside a running operation")
	}
	a.busy = false
	a.runCall()
	if a.proposal == nil || a.popup == nil || w.asked != 1 {
		t.Fatalf("the command was not offered afterwards: asked %d, %q", w.asked, a.notice)
	}
}

// TestADueCompactionComesBeforeEveryGateOfACommand and is asked about once for it, whatever the user answers.
func TestADueCompactionComesBeforeEveryGateOfACommand(t *testing.T) {
	for how, end := range map[string]func(*App){
		"declined": func(a *App) { a.menuKey(key("n")) },
		"made": func(a *App) {
			a.popup, a.busy, a.compacting = nil, true, true
			a.finishCompact(compactMsg{owner: a.conversation, Session: a.Session.Clone()})
		},
		"failed": func(a *App) {
			a.popup, a.busy, a.compacting = nil, true, true
			a.finishCompact(compactMsg{owner: a.conversation, Session: a.Session.Clone(), Err: errors.New("no memory")})
		},
	} {
		for _, typing := range []bool{false, true} {
			var w waits
			a, _ := gatedApp(t, w.gate())
			a.Config.Compact.Mode, a.Config.Compact.Threshold = "ask", 0
			if typing {
				a.Prompt.Set("half a thought")
			}
			makes(a, "request_command", gatedCalls["request_command"])
			a.advance()
			if w.asked != 0 || !typing && !a.popup.asks("compaction") || typing && (a.held == nil || a.held.owner != "compaction") {
				t.Fatalf("%s, typing %t: the gate was asked %d times before the compaction", how, typing, w.asked)
			}
			a.Prompt.Set("")
			quiet(a)
			a.openHeld(false)
			end(a)
			quiet(a)
			a.advance()
			if w.asked != 1 || a.popup != nil || a.held != nil || a.agentStopped {
				t.Fatalf("%s, typing %t: the gate was asked %d times, popup %+v: %q", how, typing, w.asked, a.popup, a.notice)
			}
			w.settle(decision{Verdict: "replace", Arguments: json.RawMessage(`{"command":"printf other","reason":"test"}`)}, nil)
			if w.asked != 2 || a.popup != nil {
				t.Fatalf("%s, typing %t: the changed command was asked about %d times, popup %+v", how, typing, w.asked, a.popup)
			}
		}
	}
}

// TestACallThatCannotBeMadeIsRefusedBeforeItsGates tells the model what is wrong with a call and asks nobody.
func TestACallThatCannotBeMadeIsRefusedBeforeItsGates(t *testing.T) {
	for call, told := range map[[2]string]string{
		{"missing", `{}`}:                    "no tool named missing",
		{"lookup", `{"key":7}`}:              "key",
		{"work", `{"key":"wraith::NOBODY"}`}: "NOBODY",
	} {
		asked := 0
		a, seen := gatedApp(t, says("first", &asked, func(*pendingCall) (decision, error) { return decision{Verdict: "allow"}, nil }))
		_, id := makes(a, call[0], call[1])
		drain(t, a)
		m := a.Session.Messages
		if len(m) < 2 || m[1].Evidence == nil || !strings.Contains(m[1].Evidence.Error, "the call was not made") || !strings.Contains(m[1].Evidence.Error, told) || len(seen) != 1 {
			t.Fatalf("%v: the model was not told: %+v, %d requests", call, m, len(seen))
		}
		if asked != 0 || m[1].Call == nil || m[1].Call.ID != id || len(a.jobs.Snapshot()) != 0 || a.proposal != nil {
			t.Fatalf("%v: asked %d, %+v", call, asked, m[1])
		}
	}
}

// TestAGateCannotMakeACommandInvalid refuses a command a gate changed into none, and tells the model.
func TestAGateCannotMakeACommandInvalid(t *testing.T) {
	asked := 0
	a, seen := gatedApp(t, says("first", &asked, func(*pendingCall) (decision, error) {
		return decision{Verdict: "replace", Arguments: json.RawMessage(`{"command":" ","reason":"test"}`)}, nil
	}))
	makes(a, "request_command", gatedCalls["request_command"])
	drain(t, a)
	if m := a.Session.Messages; asked != 1 || len(m) < 2 || !strings.Contains(m[1].Content, "the call to request_command was not made") || len(seen) != 1 || a.proposal != nil {
		t.Fatalf("asked %d, %d requests, %+v", asked, len(seen), m)
	}
}

// TestAGateWorksForTheConversationThatAsked settles a call of a background conversation there, and withdraws the
// question when that conversation ends.
func TestAGateWorksForTheConversationThatAsked(t *testing.T) {
	for _, ends := range []bool{false, true} {
		var w waits
		a, _ := gatedApp(t, w.gate())
		beside := &conversation{Session: session.New("test-model"), Client: a.Client, generation: session.ID(), notice: ""}
		a.background = map[string]*conversation{beside.Session.ID: beside}
		a.within(beside, func() tea.Cmd {
			cmd, _ := makes(a, "work", `{"key":"alpha"}`)
			return cmd
		})
		if ends {
			a.within(beside, func() tea.Cmd { a.finish("failed", ""); return nil })
			if w.ctx.Err() == nil {
				t.Fatal("the question outlived its conversation")
			}
		}
		w.settle(decision{Verdict: "allow"}, nil)
		jobs := a.jobs.Snapshot()
		if ends && len(jobs) != 0 || !ends && (len(jobs) != 1 || jobs[0].Record.Session != beside.Session.ID) {
			t.Fatalf("ended %t: %+v", ends, jobs)
		}
	}
}

// TestACallKeepsTheGatesItBeganWith refuses a call whose gate is gone, also when it was the only one or had allowed
// it, and begins again at the first gate when one was added or replaced.
func TestACallKeepsTheGatesItBeganWith(t *testing.T) {
	for name, c := range map[string]struct {
		change func(a *App, other gate)
		only   bool
		runs   bool
	}{
		"the only one is gone":     {func(a *App, _ gate) { a.gates = nil }, true, false},
		"one that allowed is gone": {func(a *App, _ gate) { a.gates = a.gates[1:] }, false, false},
		"one is added in front":    {func(a *App, other gate) { a.gates = append([]gate{other}, a.gates...) }, false, true},
		"one is replaced": {func(a *App, _ gate) {
			a.gates = slices.Clone(a.gates)
			a.gates[0].revision = "2"
		}, false, true},
	} {
		for _, noticed := range []bool{true, false} {
			first, other := 0, 0
			var w waits
			a, seen := gatedApp(t)
			yes := func(*pendingCall) (decision, error) { return decision{Verdict: "allow"}, nil }
			a.gates = []gate{says("first", &first, yes), w.gate()}
			if c.only {
				a.gates = a.gates[1:]
			}
			_, id := makes(a, "work", gatedCalls["work"])
			early, before := w.settle, first
			c.change(a, says("other", &other, yes))
			if noticed {
				a.advance()
			}
			early(decision{Verdict: "allow"}, nil)
			drain(t, a)

			told := answersTo(a.Session, id)
			if !c.runs {
				if len(a.jobs.Snapshot()) != 0 || len(told) != 1 || !strings.Contains(told[0].Content, "check is gone") || len(seen) != 1 {
					t.Fatalf("%s: %d jobs, told %+v", name, len(a.jobs.Snapshot()), told)
				}
				continue
			}
			if len(a.jobs.Snapshot()) != 0 || w.asked != 2 || first != before+1 || name == "one is added in front" && other != 1 {
				t.Fatalf("%s: %d jobs, asked %d, first %d, other %d", name, len(a.jobs.Snapshot()), w.asked, first, other)
			}
			w.settle(decision{Verdict: "allow"}, nil)
			if len(a.jobs.Snapshot()) != 1 {
				t.Fatalf("%s: it did not run: %q", name, a.notice)
			}
		}
	}
}

// TestGatesThatKeepChangingEndTheCall refuses a call that never comes to its last gate.
func TestGatesThatKeepChangingEndTheCall(t *testing.T) {
	a, seen := gatedApp(t)
	asked := 0
	a.gates = []gate{says("restless", &asked, func(*pendingCall) (decision, error) {
		a.gates = slices.Clone(a.gates)
		a.gates[0].revision += "x"
		return decision{Verdict: "allow"}, nil
	})}
	_, id := makes(a, "work", gatedCalls["work"])
	drain(t, a)
	if told := answersTo(a.Session, id); asked != gateRestarts+1 || len(told) != 1 || !strings.Contains(told[0].Content, "kept changing") || len(a.jobs.Snapshot()) != 0 || len(seen) != 1 {
		t.Fatalf("asked %d times, told %+v", asked, told)
	}
}

// TestRefusalsInARowEndTheTurn ends a turn whose answers ask for nothing but what is refused without the user, says so
// once, and goes on when the user or a job brings it forward.
func TestRefusalsInARowEndTheTurn(t *testing.T) {
	refused := func(int) decision { return decision{Verdict: "deny", Text: "no"} }
	for name, c := range map[string]struct {
		answer   func(asked int) decision
		requests int
	}{
		"always refused": {refused, 2*refusalsInARow - 1},
		"refused after one that ran": {func(asked int) decision {
			return decision{Verdict: map[bool]string{true: "allow", false: "deny"}[asked == 1]}
		}, 2 * refusalsInARow},
		"by the user": {func(int) decision { return decision{Verdict: "deny", Text: "no", Asked: true} }, 9},
		"with one that ran": {func(asked int) decision {
			return decision{Verdict: map[bool]string{true: "allow", false: "deny"}[asked%3 == 0]}
		}, 9},
		"by the user and more": {func(asked int) decision { return decision{Verdict: "deny", Asked: asked%4 == 0} }, 9},
	} {
		asked, requests := 0, 0
		a, _ := gatedApp(t)
		a.Config.Execution.ToolCalls = 0
		a.gates = []gate{says("guard", &asked, func(*pendingCall) (decision, error) { return c.answer(asked), nil })}
		modelCalls(a, func(string) string {
			if requests++; requests == 9 {
				return "I give up"
			}
			return "```wraith-tool\n{\"tool\":\"extension\",\"name\":\"lookup\",\"arguments\":{\"key\":\"alpha\"}}\n```"
		})
		last := func() session.Message { return a.Session.Messages[len(a.Session.Messages)-1] }
		over := func() bool { return strings.Contains(last().Content, "this turn ends here") }
		again := name == "always refused" || name == "refused after one that ran"
		cmd, _ := makes(a, "lookup", gatedCalls["lookup"])
		runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
			err := settled(ctx, loop, func() bool { return !a.busy && (over() || last().Content == "I give up") })
			if err != nil || !again {
				return err
			}
			loop(func() tea.Cmd {
				if requests != c.requests-refusalsInARow || a.agentStopped || a.owed() {
					t.Errorf("%d requests, stopped %t, owed %t", requests, a.agentStopped, a.owed())
				}
				return a.continueShared()
			})
			return settled(ctx, loop, func() bool { return !a.busy && over() })
		})
		if requests != c.requests || over() != again || a.agentStopped || a.owed() {
			t.Fatalf("%s: %d requests, stopped %t: %+v · %q", name, requests, a.agentStopped, last(), a.notice)
		}
	}
}

// TestRefusalsAreCountedByAnswer lets the assistant correct an answer whose calls were all refused, and counts none of
// which something ran.
func TestRefusalsAreCountedByAnswer(t *testing.T) {
	for name, c := range map[string]struct {
		runs, refused int
	}{"all refused": {0, 1}, "the first ran": {1, 0}} {
		asked := 0
		a, seen := gatedApp(t)
		a.gates = []gate{says("guard", &asked, func(*pendingCall) (decision, error) {
			return decision{Verdict: map[bool]string{true: "allow", false: "deny"}[asked <= c.runs]}, nil
		})}
		answer := said("looking")
		for range 6 {
			answer.Calls = append(answer.Calls, session.Call{Name: "lookup", Arguments: json.RawMessage(gatedCalls["lookup"])})
		}
		runWorkspace(t, a, a.receive(streamMsg{Serial: a.streamSerial, Final: true, Chunk: answer}), func(ctx context.Context, loop func(func() tea.Cmd)) error {
			return settled(ctx, loop, func() bool {
				return !a.busy && len(seen) == 1 && a.Session.Messages[len(a.Session.Messages)-1].Content == "noted"
			})
		})
		if asked != 6 || a.refused != c.refused || a.agentStopped {
			t.Fatalf("%s: asked %d times, %d refusals counted · %q", name, asked, a.refused, a.notice)
		}
	}
}

// TestRefusedLaunchesEndTheTurn counts a request nobody was asked about that could not start, and what is counted
// starts again with a prompt.
func TestRefusedLaunchesEndTheTurn(t *testing.T) {
	a, _ := gatedApp(t)
	a.gates = nil
	a.jobs.Close()
	requests := 0
	modelCalls(a, func(string) string {
		requests++
		return "```wraith-tool\n{\"tool\":\"extension\",\"name\":\"request_command\",\"arguments\":{\"command\":\"printf alpha\",\"reason\":\"test\"}}\n```"
	})
	cmd, _ := makes(a, "request_command", gatedCalls["request_command"])
	runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		return settled(ctx, loop, func() bool {
			return !a.busy && (requests > refusalsInARow || requests == refusalsInARow-1 && !a.owed() && a.taken() == nil)
		})
	})
	if last := a.Session.Messages[len(a.Session.Messages)-1]; requests != refusalsInARow-1 || !strings.Contains(last.Content, "this turn ends here") {
		t.Fatalf("%d requests: %+v · %q", requests, last, a.notice)
	}

	a, _ = gatedApp(t)
	a.refused = refusalsInARow - 1
	a.Prompt.Set("try something else")
	a.submit()
	admitted(t, a, a.conversation)
	if a.refused != 0 {
		t.Fatal("a prompt does not start a new count")
	}
}

// TestAFailedLaunchGoesOnAfterAMenu keeps the turn owed while something is on screen.
func TestAFailedLaunchGoesOnAfterAMenu(t *testing.T) {
	a, seen := gatedApp(t)
	a.gates = nil
	cmd, id := makes(a, "request_command", `{"command":"printf alpha > made.txt","reason":"test"}`)
	if a.historyWork == nil {
		t.Fatalf("no file history before the command: %q", a.notice)
	}
	a.popup = &menu{Kind: "help", Title: "help"}
	a.jobs.Close()
	runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		if err := settled(ctx, loop, func() bool { return len(answersTo(a.Session, id)) == 1 }); err != nil {
			return err
		}
		loop(func() tea.Cmd {
			if a.busy || !a.owed() {
				t.Errorf("the turn is lost behind the menu: %q", a.notice)
			}
			a.popup = nil
			return nil
		})
		return settled(ctx, loop, func() bool { return !a.busy && len(seen) == 1 })
	})
}

// TestARefusalStandsWhenItsGatesGoAway refuses a call whose checks kept changing, also when none is left by the time
// the conversation is free.
func TestARefusalStandsWhenItsGatesGoAway(t *testing.T) {
	var w waits
	a, _ := gatedApp(t)
	a.gates = []gate{w.gate()}
	_, id := makes(a, "work", gatedCalls["work"])
	a.popup = &menu{Kind: "help", Title: "help"}
	a.taken().gating.restarts = gateRestarts
	a.gates = []gate{{name: w.gate().name, revision: "next", decide: w.gate().decide}}
	a.runCall()
	a.gates, a.popup = nil, nil
	a.runCall()
	drain(t, a)
	if told := answersTo(a.Session, id); len(a.jobs.Snapshot()) != 0 || len(told) != 1 || !strings.Contains(told[0].Content, "kept changing") {
		t.Fatalf("%d jobs, told %+v", len(a.jobs.Snapshot()), told)
	}
}

// TestAStopByAGateSaysSo names no decline where nobody declined.
func TestAStopByAGateSaysSo(t *testing.T) {
	asked := 0
	a, _ := gatedApp(t, says("guard", &asked, func(*pendingCall) (decision, error) { return decision{Verdict: "stop", Text: "no more"}, nil }))
	answer := said("looking")
	for range 2 {
		answer.Calls = append(answer.Calls, session.Call{Name: "lookup", Arguments: json.RawMessage(gatedCalls["lookup"])})
	}
	a.receive(streamMsg{Serial: a.streamSerial, Final: true, Chunk: answer})
	if last := a.Session.Messages[len(a.Session.Messages)-1]; !a.agentStopped || !strings.Contains(last.Content, "the one before them was refused") {
		t.Fatalf("%+v", last)
	}
}

// TestAWaitingGateIsNamed says in the status line what a call waits for.
func TestAWaitingGateIsNamed(t *testing.T) {
	var w waits
	a, _ := gatedApp(t, w.gate())
	makes(a, "work", gatedCalls["work"])
	if got := a.activity(a.conversation); got.prefix+got.subject+got.suffix != "waiting for the slow check" {
		t.Fatalf("got %+v", got)
	}
}

// TestACallRunsWithTheSettingsItsGatesSaw keeps the directory, shell and time limit a call was prepared with, whatever
// is set while a gate thinks it over.
func TestACallRunsWithTheSettingsItsGatesSaw(t *testing.T) {
	for _, name := range []string{"request_command", "work"} {
		var w waits
		a, _ := gatedApp(t)
		a.gates = []gate{w.gate()}
		before, after := t.TempDir(), t.TempDir()
		a.Config.Terminal.Directory, a.Config.Shell, a.Config.Execution.CommandTimeout = before, []string{"sh"}, "7s"
		makes(a, name, gatedCalls[name])
		a.Config.Terminal.Directory, a.Config.Shell, a.Config.Execution.CommandTimeout = after, []string{"bash"}, "9s"

		p, err := a.toolOf(name).propose(a.taken())
		if err != nil {
			t.Fatal(err)
		}
		if name == "request_command" {
			err = a.prepareProposal(p)
		}
		if err != nil || p.timeout != 7*time.Second || name == "request_command" && (p.launch.Directory != resolved(before) || p.launch.Shell != "sh") {
			t.Fatalf("%s runs in %s with %s for %s: %v", name, p.launch.Directory, p.launch.Shell, p.timeout, err)
		}
		w.settle(decision{Verdict: "allow"}, nil)
		if jobs := a.jobs.Snapshot(); len(jobs) != 1 || name == "request_command" && (jobs[0].Record.Directory != resolved(before) || jobs[0].Record.Shell != "sh") {
			t.Fatalf("%s: %+v · %q", name, jobs, a.notice)
		}
	}

	var w waits
	a, seen := gatedApp(t, w.gate())
	before := t.TempDir()
	a.Config.Terminal.Directory = before
	makes(a, "lookup", gatedCalls["lookup"])
	a.Config.Terminal.Directory = t.TempDir()
	cmd := w.settle(decision{Verdict: "allow"}, nil)
	if call := a.made(); call == nil || call.directory != before {
		t.Fatalf("a tool answered in place looks elsewhere: %+v", call)
	}
	runWorkspace(t, a, cmd, func(ctx context.Context, _ func(func() tea.Cmd)) error { return sent(ctx, seen, "value of") })
}

// TestAGateThatIsGoneIsNoLongerAsked ends its question although the refusal has to wait, and a job that starts begins
// a new count of refusals.
func TestAGateThatIsGoneIsNoLongerAsked(t *testing.T) {
	var w waits
	a, _ := gatedApp(t, w.gate())
	makes(a, "work", gatedCalls["work"])
	a.gates, a.popup = nil, &menu{Kind: "help", Title: "help"}
	a.runCall()
	if a.taken() == nil || w.ctx.Err() == nil {
		t.Fatalf("the question stays open: %q", a.notice)
	}

	a, _ = gatedApp(t)
	a.gates, a.refused = nil, refusalsInARow-1
	makes(a, "work", gatedCalls["work"])
	if len(a.jobs.Snapshot()) != 1 || a.refused != 0 {
		t.Fatalf("%d jobs, %d refusals counted", len(a.jobs.Snapshot()), a.refused)
	}
}

// TestAChangedRequestSaysWhoChangedIt tells the assistant and the user, for every kind of call, and says nothing when
// the arguments are the same again.
func TestAChangedRequestSaysWhoChangedIt(t *testing.T) {
	for name := range gatedCalls {
		for value, says := range map[string]bool{"beta": true, "alpha": false} {
			a, _ := gatedApp(t)
			a.gates = []gate{{name: "guard", decide: func(_ context.Context, call *pendingCall, settle func(decision, error) tea.Cmd) tea.Cmd {
				if call.gating.round > 1 {
					return settle(decision{Verdict: "allow"}, nil)
				}
				arguments := strings.ReplaceAll(gatedCalls[name], "alpha", value)
				return settle(decision{Verdict: "replace", Arguments: json.RawMessage(" " + arguments)}, nil)
			}}}
			cmd, id := makes(a, name, gatedCalls[name])
			runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
				return settled(ctx, loop, func() bool { return !a.busy && len(answersTo(a.Session, id)) == 1 })
			})
			told := answersTo(a.Session, id)[0]
			if strings.Contains(told.Content, "this is not what you asked for: changed by the guard check\n") != says {
				t.Fatalf("%s %s: the assistant reads %s", name, value, told.Content)
			}
			if row := told.Activity().Headline; strings.Contains(row, "changed by the guard check") != says {
				t.Fatalf("%s %s: the row says %s", name, value, row)
			}
		}
	}
}
