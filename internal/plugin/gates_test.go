package plugin

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// TestGatesAreAskedInOrderAndBelongToTheirPackage sorts by priority and then as registered, takes each name once beside
// the same name before a request, and takes what a package registered away with it.
func TestGatesAreAskedInOrderAndBelongToTheirPackage(t *testing.T) {
	r := openTestRuntime(t, `
local none = function() end
package.preload.guard = function() return { setup = function()
 wraith.gates.add("guard.first", none, { priority = -5 })
 wraith.gates.add("guard.last", none, { priority = 5 })
 wraith.requests.before("a", none, { priority = 5 })
end } end
wraith.gates.add("b", none)
wraith.gates.add("a", none)
wraith.plugins.load("guard")
wraith.requests.before("first", none)
for name, call in pairs({
 ["a gate named a exists"] = function() wraith.gates.add("a", none) end,
 ["another package"] = function() wraith.gates.remove("guard.first") end,
 ["invalid gate name"] = function() wraith.gates.add("Not A Name", none) end,
 ["invalid gate priority"] = function() wraith.gates.add("c", none, { priority = 10001 }) end,
}) do
 local ok, err = pcall(call)
 assert(not ok and tostring(err):find(name, 1, true), tostring(err))
end
wraith.commands.create("drop", function() wraith.plugins.unload("guard") wraith.gates.remove("a") end)`)
	names := func() string {
		var all []string
		for _, asked := range append(r.Gates(), r.Requests()...) {
			all = append(all, asked.Name)
		}
		return strings.Join(all, " ")
	}
	if got := names(); got != "guard.first b a guard.last first a" {
		t.Fatalf("asked in the order %s", got)
	}

	pending, err := r.Submit(r.Manifest().Commands[0].Callback, "", nil, r.Manifest().Config)
	if err != nil {
		t.Fatal(err)
	}
	result := receiveResult(t, pending)
	if result.Err != nil {
		t.Fatal(result.Err)
	}
	if err := r.Acknowledge(result.Revision, true); err != nil {
		t.Fatal(err)
	}
	if got := names(); got != "b first" {
		t.Fatalf("left are %s", got)
	}
}

// TestAGateWaitsWithoutADeadlineAndTakesNoRoom keeps the question of a gate open beside a full house of other work, and
// leaves nothing behind.
func TestAGateWaitsWithoutADeadlineAndTakesNoRoom(t *testing.T) {
	r := openTestRuntime(t, `
wraith.gates.add("guard", function() end)
wraith.tools.register("work", { description = "work", parameters = { type = "object" }, run = function() end })`)
	gate, tool := r.Gates()[0], r.Manifest().Tools[0]
	for range 200 {
		asked, err := r.BeginInvocation(t.Context(), InvocationRequest{Binding: gate.Binding(), Data: json.RawMessage(`{}`)})
		if err != nil {
			t.Fatal(err)
		}
		if _, limited := r.invocations.context(asked.ID).Deadline(); limited {
			t.Fatal("the question of a gate runs out")
		}
		asked.Close()
	}
	if left := len(r.invocations.records); left != 0 {
		t.Fatalf("%d questions left behind", left)
	}
	for range 100 {
		waiting, err := r.BeginInvocation(t.Context(), InvocationRequest{Binding: gate.Binding(), Data: json.RawMessage(`{}`)})
		if err != nil {
			t.Fatal(err)
		}
		defer waiting.Close()
	}

	binding := InvocationBinding{"tool", "work", "run", tool.Owner, tool.Lease, tool.Callback, tool.Revision}
	asked, err := r.BeginInvocation(t.Context(), InvocationRequest{Binding: gate.Binding(), Data: json.RawMessage(`{}`)})
	if err != nil {
		t.Fatal(err)
	}
	defer asked.Close()
	for i := range 33 {
		call, err := r.BeginInvocation(t.Context(), InvocationRequest{Binding: binding, Data: json.RawMessage(`{}`)})
		if (err == nil) != (i < 32) {
			t.Fatalf("call %d: %v", i, err)
		}
		if err == nil {
			defer call.Close()
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	second, err := r.BeginInvocation(ctx, InvocationRequest{Binding: gate.Binding(), Data: json.RawMessage(`{}`)})
	if err != nil {
		t.Fatalf("no room for a gate: %v", err)
	}
	defer second.Close()
	cancel()
	if event, err := second.Next(t.Context()); err == nil && event.Error == "" {
		t.Fatalf("it outlives its question: %+v", event)
	}
}
