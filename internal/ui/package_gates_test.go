package ui

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/session"
)

// scopeGate answers as the call itself says, so one gate shows every answer.
const scopeGate = `
wraith.gates.add("scope", function(ctx)
 local say = (ctx.data.details and ctx.data.details.text or ctx.data.arguments.key):match("%a+$")
 local answers = {
  allow={decision="allow"}, deny={decision="deny",text="told "..wraith.json.encode(ctx.data)}, stop={decision="stop",text="told to stop"},
  replace={decision="replace",arguments=ctx.data.details and {command="printf allow",reason="test"} or {key="allow"}},
  swap={decision="replace",arguments=ctx.data.details and {command="printf private.example deny",reason="test"} or {key="private.example deny"}},
  odd={decision="maybe"}, hidden={decision="allow",hidden=true}, wrong={decision="replace",arguments={other=1}}, asked={decision="allow",asked=true},
  instead={decision="stop",asked=true,text="told to stop",prompt=" use private.example instead "}, unasked={decision="stop",text="told to stop",prompt="x"},
 }
 if wraith.json.encode(ctx.data):find("private.example", 1, true) then error("saw a private value") end
 if say == "broken" then error("the gate broke") end
 if say ~= "silent" then wraith.invocation.finish(ctx.invocation.id, answers[say]) end
end)
wraith.commands.create("ungate", function() wraith.gates.remove("scope") end)
`

// scoped is a conversation in dangerous mode, where nothing but the gate of a package holds a call.
func scoped(t *testing.T) (*App, <-chan string) {
	t.Helper()
	a, seen := gatedApp(t)
	loadPlugins(t, a, gatedTools+scopeGate)
	a.Client = a.providerClient(a.Config)
	seen = modelCalls(a, func(string) string { return "noted" })
	a.dangerous = true
	return a, seen
}

// scopedCall is a call of each kind that a gate is asked about, which tells it what to answer.
func scopedCall(name, say string) string {
	if name == "request_command" {
		return `{"command":"printf ` + say + `","reason":"test"}`
	}
	return `{"key":"` + say + `"}`
}

// TestAGateOfAPackageDecidesOnEveryCall lets each kind of call through, refuses it, ends the turn or changes it, and
// refuses it when the gate fails or says nothing valid. it is shown references, never private values.
func TestAGateOfAPackageDecidesOnEveryCall(t *testing.T) {
	for name := range gatedCalls {
		for say, c := range map[string]struct {
			runs bool
			told string
		}{
			"allow": {true, ""}, "replace": {true, ""}, "asked": {true, ""}, "deny": {false, "told {"}, "swap": {false, "told {"}, "stop": {false, "told to stop"},
			"odd": {false, "the scope check gave no valid answer"}, "broken": {false, "the gate broke"}, "wrong": {false, "was not made"},
			"unasked": {false, "the scope check gave no valid answer"},
		} {
			t.Run(name+" "+say, func(t *testing.T) {
				a, seen := scoped(t)
				a.environmentCommand("set TARGET=private.example", false)
				a.popup = nil
				cmd, id := makes(a, name, scopedCall(name, "private.example wraith::TARGET "+say))
				runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
					return settled(ctx, loop, func() bool {
						return !a.busy && len(answersTo(a.Session, id)) == 1 && (a.agentStopped || len(seen) == 1)
					})
				})
				told := answersTo(a.Session, id)[0]
				if ran := told.Evidence != nil && told.Evidence.Error == ""; ran != c.runs || !strings.Contains(told.Content, c.told) || strings.Contains(told.Content, "private.example") || a.agentStopped != (say == "stop") {
					t.Fatalf("ran %t: %+v · %q", ran, told, a.notice)
				}
				if say == "replace" && strings.Contains(told.Content, "wraith::TARGET") {
					t.Fatalf("it ran as the assistant asked for: %s", told.Content)
				}
				if counted := a.toolCalls; counted != map[bool]int{true: 0, false: 1}[say == "asked"] {
					t.Fatalf("%d calls counted", counted)
				}
				if say != "deny" && say != "swap" {
					return
				}
				var data gateData
				text := strings.TrimPrefix(told.Content, "told ")
				if json.Unmarshal([]byte(text), &data) != nil || data.Changed != map[string]string{"swap": "the scope check"}[say] {
					t.Fatalf("changed by %q: %s", data.Changed, text)
				}
				if say == "swap" {
					return
				}
				if err := json.Unmarshal([]byte(text), &data); err != nil || data.ID != id || data.Tool != name || data.Session != a.Session.ID || data.Directory == "" || data.Turn != a.turn() || (data.Approval == "none") == (name == "request_command") {
					t.Fatalf("the gate was shown %s: %v", text, err)
				}
				if d := data.Details; (d != nil) != (name == "request_command") || d != nil && (d.Text != "printf wraith::TARGET wraith::TARGET deny" || d.Shell == "" || d.Timeout == "" || d.Directory == "") {
					t.Fatalf("the gate was shown %+v", d)
				}
			})
		}
	}
}

// TestAGateMayKeepTheOutputFromTheAssistant for what runs as a job, whose output the user can share later. what is
// answered in place has nothing else to say, so it does not run.
func TestAGateMayKeepTheOutputFromTheAssistant(t *testing.T) {
	for name, output := range map[string]string{"work": "worked on", "request_command": "alpha-hidden", "lookup": "value of"} {
		a, seen := scoped(t)
		call := scopedCall(name, "hidden")
		if name == "request_command" {
			call = `{"command":"printf 'alpha%s' -hidden","reason":"test"}`
		}
		cmd, id := makes(a, name, call)
		runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
			return settled(ctx, loop, func() bool { return !a.busy && len(answersTo(a.Session, id)) == 1 && len(seen) == 1 })
		})
		told := answersTo(a.Session, id)[0]
		if ran := told.Evidence != nil && told.Evidence.Hidden; ran == (name == "lookup") || strings.Contains(<-seen, output) || !ran && !strings.Contains(told.Content, "no valid answer") {
			t.Fatalf("%s: %+v", name, told)
		}
		if name == "lookup" {
			continue
		}
		if r, err := a.history().Load(told.Evidence.ID); err != nil || !strings.Contains(r.Output, output) || !r.OutputHidden {
			t.Fatalf("%s: the user has no output to share: %+v %v", name, r, err)
		}
	}
}

// TestAGateKnowsHowAToolWasRegisteredAndWhichTurnItIs so that it can ask as the tool says and allow the rest of a turn.
func TestAGateKnowsHowAToolWasRegisteredAndWhichTurnItIs(t *testing.T) {
	a := pluginFixture(t, `
for _, approval in ipairs({ "required", "read_only", "none" }) do
 wraith.tools.register(approval, { description = "is " .. approval, approval = approval, parameters = { type = "object" }, run = function() end })
end`)
	modelCalls(a, func(string) string { return "noted" })
	shown := func(name string) (data gateData) {
		raw, err := a.gateData(&pendingCall{Call: session.Call{Name: name, Arguments: json.RawMessage(`{}`)}, prepared: &preparedCall{}})
		if err == nil {
			err = json.Unmarshal(raw, &data)
		}
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	for _, name := range []string{"required", "read_only", "none"} {
		if got := shown(name); got.Approval != name || got.Description != "is "+name || got.Package != "init.lua" {
			t.Errorf("%s is shown as %+v", name, got)
		}
	}
	first := shown("none").Turn
	if first == "" || shown("required").Turn != first {
		t.Fatal("two calls of one turn are told apart")
	}
	runWorkspace(t, a, prompt(a, "go on")(), func(ctx context.Context, loop func(func() tea.Cmd)) error {
		return settled(ctx, loop, func() bool { return len(holding(a.Session, "noted")) == 1 && !a.busy })
	})
	if shown("none").Turn == first {
		t.Fatal("a new prompt goes on with the old turn")
	}
}

// TestAGateMaySayWhatTheUserSaidInstead sends their words once the turn ended, in the conversation that made the call.
func TestAGateMaySayWhatTheUserSaidInstead(t *testing.T) {
	for _, where := range []string{"on screen", "beside it"} {
		a, seen := scoped(t)
		a.environmentCommand("set TARGET=private.example", false)
		a.popup = nil
		c := a.shown
		if where == "beside it" {
			c = &conversation{Session: session.New(a.Session.Model), Client: a.Client, Info: a.Info, Variables: a.Variables, told: -1}
			c.Session.Parent, c.Session.Provider, c.Session.Directory = a.Session.ID, a.Session.Provider, a.Session.Directory
			a.background = map[string]*conversation{c.Session.ID: c}
		}
		a.Prompt.Set("half a line")
		var id string
		first := a.within(c, func() (cmd tea.Cmd) {
			cmd, id = makes(a, "work", scopedCall("work", "instead"))
			return cmd
		})
		runWorkspace(t, a, first, func(ctx context.Context, loop func(func() tea.Cmd)) error {
			if err := sent(ctx, seen, "use wraith::TARGET instead"); err != nil {
				return err
			}
			return settled(ctx, loop, func() bool { return !c.busy && len(holding(c.Session, "noted")) == 1 })
		})
		said := holding(c.Session, "use wraith::TARGET instead")
		if len(said) != 1 || said[0].Role != "user" || len(answersTo(c.Session, id)) != 1 || a.Prompt.String() != "half a line" {
			t.Fatalf("%s: %+v, draft %q", where, c.Session.Messages, a.Prompt.String())
		}
	}
}

// TestWhatTheUserSaidInsteadIsKept when they stop the turn, or want to leave, before the answer of the gate is acted on.
func TestWhatTheUserSaidInsteadIsKept(t *testing.T) {
	for _, how := range []string{"cancel", "clear", "quit"} {
		a, _ := scoped(t)
		before := a.Session.ID
		call := session.Call{ID: "call_" + session.ID(), Name: "work", Arguments: json.RawMessage(scopedCall("work", "instead"))}
		a.queueCalls([]session.Call{call})
		a.calls[0].taken = true
		a.calls[0].gating.answer = &decision{Verdict: "stop", Asked: true, Text: "told to stop", Prompt: "use another host"}
		switch how {
		case "clear":
			a.sessionCommand("clear", "")
		case "quit":
			a.quit()
			select {
			case <-a.done:
				t.Fatal("wraith quit over words nobody sent")
			default:
			}
		}
		a.cancelInput()
		if a.Session.ID != before || a.Prompt.String() != "use another host" || len(a.queued) != 0 || len(answersTo(a.Session, call.ID)) != 1 {
			t.Fatalf("%s: draft %q, queued %q, %+v", how, a.Prompt.String(), a.queued, a.Session.Messages)
		}
	}
}

// TestAGateOfAPackageThatGoesAwayLetsNothingRun ends the question with the turn, refuses the call when the gate is
// removed while it is asked, and asks the one that took its place after a reload.
func TestAGateOfAPackageThatGoesAwayLetsNothingRun(t *testing.T) {
	for how, told := range map[string]string{"stopped": "", "removed": "the scope check is gone", "loaded again": "told by the next one"} {
		a, _ := scoped(t)
		cmd, id := makes(a, "work", scopedCall("work", "silent"))
		runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
			if err := settled(ctx, loop, func() bool { return a.taken() != nil && a.taken().gating.asking != nil }); err != nil {
				return err
			}
			loop(func() tea.Cmd {
				switch how {
				case "removed":
					return a.runCommand("ungate")
				case "loaded again":
					before := a.plugins
					loadPlugins(t, a, gatedTools+`wraith.gates.add("scope", function(ctx) wraith.invocation.finish(ctx.invocation.id, {decision="deny",text="told by the next one"}) end)`)
					before.Close()
					return a.watchPluginInvocations(a.plugins)
				}
				a.interrupt()
				return nil
			})
			return settled(ctx, loop, func() bool { return !a.busy && a.taken() == nil && len(answersTo(a.Session, id)) == 1 })
		})
		if answer := answersTo(a.Session, id)[0]; !strings.Contains(answer.Content, told) || len(a.jobs.Snapshot()) != 0 {
			t.Fatalf("%s: %+v, %d jobs", how, answer, len(a.jobs.Snapshot()))
		}
	}
}

const preparedTools = `
local function prepare(ctx)
 local key = ctx.data.arguments.key
 if key == "broken" then error("cannot look") end
 if key == "odd" then wraith.invocation.finish(ctx.invocation.id, {details={kind="picture",text=""}}) return end
 wraith.invocation.finish(ctx.invocation.id, {details={kind="diff",text="+"..key,path=ctx.data.directory.."/notes"},state={seen=key}})
end
local function run(ctx) wraith.invocation.finish(ctx.invocation.id, "state "..wraith.json.encode(ctx.data.state)) end
local parameters = {type="object",required={"key"},properties={key={type="string"}}}
wraith.tools.register("place",{description="in place",inline=true,parameters=parameters,prepare=prepare,run=run})
wraith.tools.register("job",{description="as a job",approval="none",parameters=parameters,prepare=prepare,run=run})
`

// TestAToolLooksBeforeItsCallIsDecidedOn shows what a tool found to the gates, with references, gives it its state
// back, looks again after a change, and refuses the call when it could not look.
func TestAToolLooksBeforeItsCallIsDecidedOn(t *testing.T) {
	for _, name := range []string{"place", "job"} {
		for key, c := range map[string]struct {
			gates bool
			asked int
			told  string
		}{
			"private.example": {true, 1, `state {"seen":"wraith::TARGET"}`},
			"alone":           {false, 0, `state {"seen":"alone"}`},
			"changed":         {true, 2, `state {"seen":"again"}`},
			"broken":          {true, 0, "cannot look"},
			"odd":             {true, 0, "it gave no valid answer"},
		} {
			a := pluginFixture(t, preparedTools)
			modelCalls(a, func(string) string { return "noted" })
			a.dangerous, a.generation, a.agentStopped = true, "turn", false
			a.environmentCommand("set TARGET=private.example", false)
			a.popup, a.gates = nil, nil
			asked, saw := 0, ""
			if c.gates {
				a.gates = []gate{says("guard", &asked, func(call *pendingCall) (decision, error) {
					data, err := a.gateData(call)
					saw = string(data)
					if key == "changed" && asked == 1 {
						return decision{Verdict: "replace", Arguments: json.RawMessage(`{"key":"again"}`)}, err
					}
					return decision{Verdict: "allow"}, err
				})}
			}
			cmd, id := makes(a, name, `{"key":"`+key+`"}`)
			runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
				return settled(ctx, loop, func() bool { return !a.busy && len(answersTo(a.Session, id)) == 1 })
			})
			if told := strings.ReplaceAll(answersTo(a.Session, id)[0].Content, `\"`, `"`); asked != c.asked || !strings.Contains(told, c.told) {
				t.Fatalf("%s %s: asked %d times, told %s", name, key, asked, told)
			}
			if key == "private.example" && (!strings.Contains(saw, `"kind":"diff","text":"+wraith::TARGET"`) || strings.Contains(saw, "private.example")) {
				t.Fatalf("%s: the gate was shown %s", name, saw)
			}
		}
	}
}

// TestAGateIsKnownByNoOtherName refuses a call whose gate was removed while it was asked, also where the tool that looks
// first or the approval could be taken for it.
func TestAGateIsKnownByNoOtherName(t *testing.T) {
	for _, name := range []string{"looks", "approval"} {
		a, _ := scoped(t)
		loadPlugins(t, a, `
wraith.tools.register("looks", {description="looks first", inline=true, parameters={type="object",properties={key={type="string"}}},
 prepare=function(ctx) wraith.invocation.finish(ctx.invocation.id, {}) end,
 run=function(ctx) wraith.invocation.finish(ctx.invocation.id, "it ran") end})
wraith.gates.add("`+name+`", function(ctx) end)
wraith.commands.create("ungate", function() wraith.gates.remove("`+name+`") end)`)
		cmd, id := makes(a, "looks", `{"key":"a"}`)
		runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
			err := settled(ctx, loop, func() bool {
				return a.taken() != nil && a.taken().gating.asking != nil && a.taken().gating.passed == 1
			})
			if err != nil {
				return err
			}
			loop(func() tea.Cmd { return a.runCommand("ungate") })
			return settled(ctx, loop, func() bool { return !a.busy && len(answersTo(a.Session, id)) == 1 })
		})
		if told := answersTo(a.Session, id)[0].Content; !strings.Contains(told, "the "+name+" check is gone") {
			t.Fatalf("%s: told %q", name, told)
		}
	}
}

// TestWhatAGateSaysIsHiddenBeforeItIsCut leaves no part of a private value at the end of a long text, and no traceback
// behind an error.
func TestWhatAGateSaysIsHiddenBeforeItIsCut(t *testing.T) {
	for how, answer := range map[string]string{
		"long":   `wraith.invocation.finish(ctx.invocation.id, {decision="deny", text=string.rep("x",1990).."private.example", shown=string.rep("y",1990).."private.example"})`,
		"broken": `error("no private.example")`,
	} {
		a, _ := scoped(t)
		loadPlugins(t, a, gatedTools+`wraith.gates.add("scope", function(ctx) `+answer+` end)`)
		a.environmentCommand("set TARGET=private.example", false)
		a.popup = nil
		cmd, id := makes(a, "work", gatedCalls["work"])
		runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
			return settled(ctx, loop, func() bool { return !a.busy && len(answersTo(a.Session, id)) == 1 })
		})
		told := answersTo(a.Session, id)[0]
		if said := told.Content + told.Shown; strings.Contains(said, "private") || strings.Contains(said, "traceback") {
			t.Fatalf("%s: %q", how, said)
		}
	}
}

// TestAGateAnswersTwoConversationsAtOnce gives each its own answer when both wait, and an agent that ends through
// refusals says why.
func TestAGateAnswersTwoConversationsAtOnce(t *testing.T) {
	a, _ := scoped(t)
	loadPlugins(t, a, gatedTools+`
local seen, count = {}, 0
local function answer(id, who)
 if count < 2 then return wraith.timer.start(5, function() answer(id, who) end) end
 wraith.invocation.finish(id, {decision="deny", text="not for "..who.."\nsecond line"})
end
wraith.gates.add("scope", function(ctx)
 local who = ctx.data.session
 if not seen[who] then seen[who], count = true, count + 1 end
 answer(ctx.invocation.id, who)
end)`)
	a.Client = a.providerClient(a.Config)
	mine := a.Session.ID
	modelCalls(a, func(all string) string {
		if strings.Contains(all, "not for "+mine) {
			return "noted"
		}
		return "```wraith-tool\n{\"tool\":\"extension\",\"name\":\"lookup\",\"arguments\":{\"key\":\"alpha\"}}\n```"
	})
	var agent *conversation
	var report *conversationReport
	cmd, id := makes(a, "work", gatedCalls["work"])
	runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		loop(func() tea.Cmd {
			started, cmd, err := a.startConversation(conversationSpec{Prompt: "go"}, func(r conversationReport) { report = &r })
			if err != nil {
				t.Error(err)
			}
			agent = started
			return cmd
		})
		return settled(ctx, loop, func() bool {
			return !a.busy && len(answersTo(a.Session, id)) == 1 && report != nil
		})
	})
	if told := answersTo(a.Session, id)[0].Content; told != "not for "+mine+"\nsecond line" {
		t.Fatalf("told %q", told)
	}
	if !strings.Contains(report.Notice, "everything it asked for was refused") || !strings.HasSuffix(report.Notice, "not for "+agent.Session.ID) {
		t.Fatalf("the agent reports %+v", report)
	}
}

// TestAToolMayRunACommandAsTheWorkspaceDoes and is shown to a gate the same way. where no package decides, one that
// asks for approval does not run.
func TestAToolMayRunACommandAsTheWorkspaceDoes(t *testing.T) {
	const shell = `
wraith.tools.register("shell", {
 description = "run a command", inline = true, approval = "required",
 parameters = { type = "object", properties = { command = { type = "string" }, background = { type = "boolean" }, timeout_ms = { type = "integer" } } },
 prepare = function(ctx)
  local wanted = ctx.data.arguments
  wraith.invocation.finish(ctx.invocation.id, { details = { kind = "command", text = wanted.command, background = wanted.background, timeout_ms = wanted.timeout_ms } })
 end,
 run = function(ctx) wraith.invocation.finish(ctx.invocation.id, "ran") end,
})`
	const teller = `wraith.gates.add("scope", function(ctx) wraith.invocation.finish(ctx.invocation.id, { decision = "deny", text = wraith.json.encode(ctx.data) }) end)`
	details := func(name, arguments, gate string) (string, *callDetails) {
		a, _ := gatedApp(t)
		loadPlugins(t, a, shell+gate)
		a.Client = a.providerClient(a.Config)
		modelCalls(a, func(string) string { return "noted" })
		link := filepath.Join(t.TempDir(), "link")
		if err := os.Symlink(t.TempDir(), link); err != nil {
			t.Fatal(err)
		}
		a.Config.Terminal.Directory = link
		a.environmentCommand("set TARGET=private.example", false)
		a.popup = nil
		cmd, id := makes(a, name, arguments)
		runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
			return settled(ctx, loop, func() bool { return !a.busy && len(answersTo(a.Session, id)) == 1 })
		})
		told := answersTo(a.Session, id)[0].Content
		var data gateData
		if gate == "" {
			return told, nil
		}
		if err := json.Unmarshal([]byte(told), &data); err != nil || data.Details == nil || data.Approval != "required" {
			t.Fatalf("the gate was shown %s: %v", told, err)
		}
		if base := filepath.Base(data.Details.Directory); base == "link" {
			t.Fatalf("the command runs in %s", data.Details.Directory)
		}
		data.Details.Directory = ""
		return told, data.Details
	}

	_, own := details("request_command", `{"command":"printf wraith::TARGET","reason":"test","background":true}`, teller)
	told, given := details("shell", `{"command":"printf wraith::TARGET","background":true}`, teller)
	if !reflect.DeepEqual(own, given) || strings.Contains(told, "private.example") {
		t.Fatalf("%+v is not %+v: %s", given, own, told)
	}
	if _, given = details("shell", `{"command":"true","timeout_ms":90000}`, teller); given.Timeout != "1m30s" || given.Background {
		t.Fatalf("%+v", given)
	}
	if told, _ = details("shell", `{"command":"true"}`, ""); !strings.Contains(told, "it needs an approval package") {
		t.Fatal(told)
	}
}

// TestAToolKnowsWhoChangedItsCall when it prepares the call and when it runs, and that nobody did.
func TestAToolKnowsWhoChangedItsCall(t *testing.T) {
	const teller = `
wraith.tools.register("tell", {
 description = "tell", inline = true, parameters = { type = "object", properties = { key = { type = "string" } } },
 prepare = function(ctx) wraith.invocation.finish(ctx.invocation.id, { state = "[" .. ctx.data.changed .. "]" }) end,
 run = function(ctx) wraith.invocation.finish(ctx.invocation.id, "prepared by " .. ctx.data.state .. ", run by [" .. ctx.data.changed .. "]") end,
})
wraith.gates.add("guard", function(ctx)
 local wrong = ctx.data.arguments.key == "wrong"
 wraith.invocation.finish(ctx.invocation.id, { decision = wrong and "replace" or "allow", arguments = wrong and { key = "right" } or nil })
end)`
	for key, by := range map[string]string{"wrong": "the guard check", "right": ""} {
		a := pluginFixture(t, teller)
		modelCalls(a, func(string) string { return "noted" })
		a.generation, a.agentStopped = session.ID(), false
		cmd, id := makes(a, "tell", `{"key":"`+key+`"}`)
		runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
			return settled(ctx, loop, func() bool { return !a.busy && len(answersTo(a.Session, id)) == 1 })
		})
		if told := answersTo(a.Session, id)[0].Content; !strings.Contains(told, "prepared by ["+by+"], run by ["+by+"]") {
			t.Fatal(told)
		}
	}
}

// TestAGateSaysWhetherTheUserFollows the turn: then calls have no limit and a full conversation asks before it is
// compacted. where gates decide by themselves neither holds, and where there is none the settings do.
func TestAGateSaysWhetherTheUserFollows(t *testing.T) {
	const allows = `function(ctx) wraith.invocation.finish(ctx.invocation.id, { decision = "allow" }) end`
	for name, c := range map[string]struct {
		gates          string
		limited, alone bool
	}{
		"none":     {"", true, false},
		"decides":  {`wraith.gates.add("scope", ` + allows + `)`, true, true},
		"attended": {`wraith.gates.add("scope", ` + allows + `) wraith.gates.add("ask", ` + allows + `, { attended = true })`, false, false},
	} {
		t.Run(name, func(t *testing.T) {
			a := pluginFixture(t, inlineTools+c.gates)
			a.gates = nil
			a.Config.Execution.Mode, a.Config.Execution.ToolCalls = "manual", 1
			modelCalls(a, func(string) string { return "noted" })
			a.generation, a.agentStopped, a.toolCalls = session.ID(), false, 1
			if a.compactsUnasked() != c.alone || strings.Contains(a.callsSection(), "at most 1") != c.limited {
				t.Errorf("compacts unasked: %v, told %q", a.compactsUnasked(), a.callsSection())
			}
			cmd, id := makes(a, "lookup", `{"key":"alpha"}`)
			runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
				return settled(ctx, loop, func() bool { return !a.busy && a.taken() == nil })
			})
			if made := len(answersTo(a.Session, id)) == 1 && strings.Contains(answersTo(a.Session, id)[0].Content, "value of alpha"); made == c.limited {
				t.Errorf("made: %v, %q", made, a.notice)
			}
		})
	}
}
