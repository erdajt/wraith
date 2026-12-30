package ui

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// savingGate answers with what the user made of a call, one text after the other, and lets a call run that is what they
// saved.
const savingGate = `
local edits, told = { %s }, false
wraith.gates.add("approval", function(ctx)
 local d = ctx.data
 if wraith.json.encode(d):find("private.example", 1, true) then error("saw a private value") end
 if told and (not d.unfit or d.unfit.reason == "" or wraith.json.encode(d.unfit.arguments) == wraith.json.encode(d.arguments)) then error("is not told of the edit") end
 told = false
 local decision = { decision = "deny", text = "asked again" }
 if edits[1] == "again" then
  decision = { decision = "replace", asked = true, arguments = d.arguments }
 elseif d.edited then
  decision = { decision = "allow", asked = true }
 elseif #edits > 0 then
  local edit = table.remove(edits, 1)
  told = edit.bad
  decision = { decision = "replace", asked = true, arguments = wraith.json.decode(edit.text) }
 end
 wraith.invocation.finish(ctx.invocation.id, decision)
end)
`

// TestTheUserEditsACallAtTheGateOfAPackage until it can run. what they saved runs with no further question, with
// references for the private values they typed.
func TestTheUserEditsACallAtTheGateOfAPackage(t *testing.T) {
	for name, c := range map[string]struct{ before, bad, good string }{
		"work":   {`{"key":"alpha"}`, `{"other":1}`, `{"key":"beta private.example"}`},
		"lookup": {`{"key":"alpha"}`, `{"key":"wraith::NOBODY"}`, `{"key":"beta private.example"}`},
	} {
		for how, want := range map[string]string{"kept": "beta", "a later gate changes it": "asked again", "a private value changes": "asked again", "without end": "changed too often"} {
			t.Run(name+" "+how, func(t *testing.T) {
				a, _ := gatedApp(t)
				edits := "{ bad = true, text = [[" + c.bad + "]] }, { text = [[" + c.good + "]] }"
				if how == "without end" {
					edits = `"again"`
				}
				loadPlugins(t, a, gatedTools+strings.Replace(savingGate, "%s", edits, 1))
				a.Client = a.providerClient(a.Config)
				modelCalls(a, func(string) string { return "noted" })
				private(a, "TARGET=private.example")
				a.popup = nil
				first := true
				a.gates = []gate{says("later", new(int), func(call *pendingCall) (decision, error) {
					if strings.Contains(string(call.Arguments), "private.example") {
						t.Errorf("the call holds a private value: %s", call.Arguments)
					}
					if !first || !strings.HasPrefix(how, "a ") {
						return decision{Verdict: "allow"}, nil
					}
					if first = false; how == "a private value changes" {
						private(a, "OTHER=something.else")
						a.popup = nil
						return decision{Verdict: "allow"}, nil
					}
					return decision{Verdict: "replace", Arguments: json.RawMessage(c.before)}, nil
				})}
				cmd, id := makes(a, name, c.before)
				runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
					return settled(ctx, loop, func() bool {
						return !a.busy && len(answersTo(a.Session, id)) == 1 && len(holding(a.Session, "noted")) == 1
					})
				})
				told := answersTo(a.Session, id)[0]
				if !strings.Contains(told.Content, want) || strings.Contains(told.Content, "private.example") {
					t.Fatalf("%+v", told)
				}
				if how == "kept" && (told.Evidence == nil || told.Evidence.Changed != "the user" || !strings.Contains(told.Evidence.Command, "wraith::TARGET")) {
					t.Fatalf("%+v", told.Evidence)
				}
			})
		}
	}
}

// TestAnEditOfTheUserLeavesRoomForAPackage that changes the call after them.
func TestAnEditOfTheUserLeavesRoomForAPackage(t *testing.T) {
	a, _ := gatedApp(t)
	loadPlugins(t, a, gatedTools+`
local edits = 0
wraith.gates.add("approval", function(ctx)
 edits = edits + 1
 local decision = { decision = "allow" }
 if edits < `+strconv.Itoa(gateRounds)+` then decision = { decision = "replace", asked = true, arguments = { key = "edit " .. edits } } end
 wraith.invocation.finish(ctx.invocation.id, decision)
end)`)
	a.Client = a.providerClient(a.Config)
	modelCalls(a, func(string) string { return "noted" })
	a.gates = []gate{says("later", new(int), func(call *pendingCall) (decision, error) {
		if strings.Contains(string(call.Arguments), "later") {
			return decision{Verdict: "allow"}, nil
		}
		return decision{Verdict: "replace", Arguments: json.RawMessage(`{"key":"later"}`)}, nil
	})}
	cmd, id := makes(a, "lookup", `{"key":"alpha"}`)
	runWorkspace(t, a, cmd, func(ctx context.Context, loop func(func() tea.Cmd)) error {
		return settled(ctx, loop, func() bool { return !a.busy && len(answersTo(a.Session, id)) == 1 })
	})
	if told := answersTo(a.Session, id)[0].Content; !strings.Contains(told, "value of later") {
		t.Fatal(told)
	}
}
