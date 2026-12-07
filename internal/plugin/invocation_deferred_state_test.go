package plugin

import (
	"reflect"
	"testing"

	lua "github.com/yuin/gopher-lua"
)

// TestDeferredTransitionsKeepCreatorAndCallerReceipts stages work without settling either request.
func TestDeferredTransitionsKeepCreatorAndCallerReceipts(t *testing.T) {
	e, original, start := deferredFixture(t)
	callback := e.L.NewFunction(func(*lua.LState) int { return 0 })
	cleanup := e.L.NewFunction(func(*lua.LState) int { return 0 })
	id, err := e.stageDeferred(original.ID, callback, cleanup)
	if err != nil {
		t.Fatal(err)
	}
	held := e.scheduled[id]
	if held.function != callback || held.owner != e.owner || held.deferred.cleanup != cleanup || held.deferred.phase != deferredHeld || !reflect.DeepEqual(held.deferred.start, start) {
		t.Fatalf("held identity changed: %+v", held)
	}
	if held.deferred.lease == "" || !e.surfaces.OwnerValid(e.owner, held.deferred.lease) || !e.dirty || len(e.effects) != 0 || e.generations[original.ID] != 1 || !e.deferredTouched[original.ID] {
		t.Fatal("capture did not reserve an owned, staged lifetime")
	}
	caller, err := e.invocations.begin(t.Context(), InvocationRequest{Binding: start.Binding, Data: start.Data})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(caller.Close)
	e.invocationID = caller.ID
	e.effects = []Effect{{Name: "notify", Argument: "keep", Invocation: caller.ID}}
	if ok, err := e.resumeDeferred(id); err != nil || !ok {
		t.Fatalf("resume: %t %v", ok, err)
	}
	if len(e.effects) != 2 || e.effects[1].Name != "schedule.callback" || e.effects[1].Argument != id || e.effects[1].Invocation != caller.ID || e.effects[1].Owner != held.owner || e.effects[1].Lease != held.deferred.lease {
		t.Fatalf("resume replaced its caller receipt: %+v", e.effects)
	}
	if e.scheduled[id].deferred.start.ID != original.ID || e.scheduled[id].deferred.phase != deferredQueued || e.invocationID != caller.ID {
		t.Fatal("resume rebound stored authority or current caller")
	}
	if ok, err := e.resumeDeferred(id); err != nil || ok || len(e.effects) != 2 {
		t.Fatalf("duplicate resume: %t %v", ok, err)
	}
	if ok, err := e.cancelDeferred(id); err != nil || !ok {
		t.Fatalf("cancel queued hold: %t %v", ok, err)
	}
	if e.scheduled[id].deferred.phase != deferredCanceling || len(e.effects) != 1 || e.effects[0].Argument != "keep" || !e.invocations.valid(original.ID) || !e.invocations.valid(caller.ID) {
		t.Fatal("staged cancellation ran early or retained its runnable effect")
	}
	for _, transition := range []func(string) (bool, error){e.resumeDeferred, e.cancelDeferred} {
		if ok, err := transition(id); err != nil || ok {
			t.Fatalf("canceling hold changed again: %t %v", ok, err)
		}
	}
}

// TestDeferredResumeBudgetFailureKeepsHeldState permits retry after caught host effect refusal.
func TestDeferredResumeBudgetFailureKeepsHeldState(t *testing.T) {
	e, call, _ := deferredFixture(t)
	id, err := e.stageDeferred(call.ID, e.L.NewFunction(func(*lua.LState) int { return 0 }), nil)
	if err != nil {
		t.Fatal(err)
	}
	for range 128 {
		e.effects = append(e.effects, Effect{Name: "schedule.callback", Argument: "existing"})
	}
	before, serial := e.captureRegistry(), e.serial
	err = e.L.CallByParam(lua.P{Fn: e.L.NewFunction(func(L *lua.LState) int {
		if _, err := e.resumeDeferred(id); err != nil {
			L.RaiseError("%v", err)
		}
		return 0
	}), Protect: true})
	if err == nil || !reflect.DeepEqual(e.captureRegistry(), before) || e.serial != serial || !e.invocations.valid(call.ID) {
		t.Fatalf("caught effect refusal changed held state: %v", err)
	}
	e.effects = nil
	if ok, err := e.resumeDeferred(id); err != nil || !ok || len(e.effects) != 1 {
		t.Fatalf("held work was not retryable: %t %v", ok, err)
	}
}

// TestDeferredRegistrySnapshotsDetachPayloadAndTransitions restores private savepoints without reusing ids.
func TestDeferredRegistrySnapshotsDetachPayloadAndTransitions(t *testing.T) {
	e, call, start := deferredFixture(t)
	callback := e.L.NewFunction(func(*lua.LState) int { return 0 })
	before := e.captureRegistry()
	id, err := e.stageDeferred(call.ID, callback, nil)
	if err != nil {
		t.Fatal(err)
	}
	accepted := e.captureRegistry()
	changed := e.scheduled[id]
	changed.deferred.start.Data[0] = '!'
	e.scheduled[id] = changed
	e.generations[call.ID] = 7
	e.deferredTouched["unrelated"] = true
	if string(accepted.scheduled[id].deferred.start.Data) != string(start.Data) || accepted.generations[call.ID] != 1 || accepted.deferredTouched["unrelated"] {
		t.Fatal("candidate changes mutated the rollback snapshot")
	}
	e.restoreRegistry(accepted)
	if ok, err := e.resumeDeferred(id); err != nil || !ok {
		t.Fatalf("resume restored hold: %t %v", ok, err)
	}
	e.restoreRegistry(before)
	if len(e.scheduled) != 0 || len(e.generations) != 0 || len(e.deferredTouched) != 0 || len(e.effects) != 0 || !e.invocations.valid(call.ID) {
		t.Fatal("rejected capture retained a lifetime or settled the request")
	}
	next, err := e.stageDeferred(call.ID, callback, nil)
	if err != nil || next == id || e.generations[call.ID] != 1 {
		t.Fatalf("rolled-back capture reused an id or generation: %q %v", next, err)
	}
}
