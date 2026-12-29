package ui

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// scopeGate answers as the call itself says, so one gate shows every answer.
const scopeGate = `
wraith.gates.add("scope", function(ctx)
 local say = (ctx.data.details and ctx.data.details.text or ctx.data.arguments.key):match("%a+$")
 local answers = {
  allow={decision="allow"}, deny={decision="deny",text="told "..wraith.json.encode(ctx.data)}, stop={decision="stop",text="told to stop"},
  replace={decision="replace",arguments=ctx.data.details and {command="printf allow",reason="test"} or {key="allow"}},
  swap={decision="replace",arguments=ctx.data.details and {command="printf private.example deny",reason="test"} or {key="private.example deny"}},
  odd={decision="maybe"}, wrong={decision="replace",arguments={other=1}}, asked={decision="allow",asked=true},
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
				if say != "deny" {
					return
				}
				var data gateData
				text := strings.TrimPrefix(told.Content, "told ")
				if err := json.Unmarshal([]byte(text), &data); err != nil || data.ID != id || data.Tool != name || data.Session != a.Session.ID || data.Directory == "" {
					t.Fatalf("the gate was shown %s: %v", text, err)
				}
				if d := data.Details; (d != nil) != (name == "request_command") || d != nil && (d.Text != "printf wraith::TARGET wraith::TARGET deny" || d.Shell == "" || d.Timeout == "" || d.Directory == "") {
					t.Fatalf("the gate was shown %+v", d)
				}
			})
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
