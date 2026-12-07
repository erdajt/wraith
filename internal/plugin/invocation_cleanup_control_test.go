package plugin

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	lua "github.com/yuin/gopher-lua"
)

// TestGenericCleanupNamesCannotClaimNativeWork preserves typed ownership across legacy callback and discard routes.
func TestGenericCleanupNamesCannotClaimNativeWork(t *testing.T) {
	e, r, _, start := cleanupFixture(t, `return function()
	error("generic route entered cleanup")
end`)
	before := e.cloneScheduler()
	result := invokeDeferredRequest(t, e, r, start.ID, "", nil)
	if len(result.Effects) != 0 || !reflect.DeepEqual(e.cloneScheduler(), before) {
		t.Fatalf("generic callback consumed native cleanup: %+v", result)
	}
	r.DiscardScheduled([]string{start.ID})
	r.discardScheduled(e)
	if len(r.discarded) != 0 || !reflect.DeepEqual(e.cloneScheduler(), before) {
		t.Fatal("generic schedule discard consumed native cleanup")
	}
}

// TestCleanupDiscardAdmissionIsBoundedAndWaiterFree retries scalar control without encoding a callback request.
func TestCleanupDiscardAdmissionIsBoundedAndWaiterFree(t *testing.T) {
	e, r, _, start := cleanupFixture(t, `return function()
	error("discard entered Lua")
end`)
	before := e.cloneScheduler()
	for range cap(r.queue) {
		if _, err := r.Submit("queued", "", nil, e.manifest.Config); err != nil {
			t.Fatal(err)
		}
	}
	waiting := len(r.waiting)
	if err := r.DiscardInvocationCleanup(start); !errors.Is(err, ErrQueueFull) || len(r.waiting) != waiting || !reflect.DeepEqual(e.cloneScheduler(), before) {
		t.Fatalf("full queue consumed cleanup or allocated a waiter: %v", err)
	}
	for len(r.queue) != 0 {
		req := <-r.queue
		req.reply.resolve(Result{Err: context.Canceled})
		delete(r.waiting, req.reply)
	}

	for _, invalid := range []InvocationStart{
		{ID: start.ID, Delivery: InvocationCallback},
		{ID: "lua.cleanup.foreign.1", Delivery: InvocationCleanup},
	} {
		if err := r.DiscardInvocationCleanup(invalid); err == nil || len(r.queue) != 0 {
			t.Fatal("invalid cleanup discard was admitted")
		}
	}
	if err := r.DiscardInvocationCleanup(start); err != nil {
		t.Fatal(err)
	}
	req := <-r.queue
	if req.cleanupDiscard != start.ID || req.reply != nil || len(req.data) != 0 || len(r.waiting) != 0 {
		t.Fatalf("discard allocated ordinary callback state: %+v", req)
	}
	e.discardCleanup(req.cleanupDiscard)
	e.discardCleanup(req.cleanupDiscard)
	if len(e.scheduled) != 0 {
		t.Fatal("typed discard retained its cleanup reservation")
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	r.ctx = ctx
	if err := r.DiscardInvocationCleanup(start); !errors.Is(err, context.Canceled) || len(r.queue) != 0 {
		t.Fatalf("closed runtime admitted cleanup discard: %v", err)
	}
}

// TestUnknownCleanupDiscardKeepsServeResponsive exercises the actual no-reply actor control branch.
func TestUnknownCleanupDiscardKeepsServeResponsive(t *testing.T) {
	r := openTestRuntime(t, `wraith.commands.create("alive", function()
	wraith.notify("still running")
end)
wraith.commands.create("hold", function()
	wraith.commands.create("unrelated", function() end)
end)`)
	held := submitManagerCommand(t, r, "hold", "")
	if held.Err != nil || held.Manifest == nil {
		t.Fatalf("registry publication did not hold the actor: %+v", held)
	}
	start := InvocationStart{ID: "lua.cleanup." + r.invocations.prefix + ".1", Delivery: InvocationCleanup}
	for range 2 {
		if err := r.DiscardInvocationCleanup(start); err != nil {
			t.Fatal(err)
		}
	}
	pending, err := r.SubmitInvocation(start, nil, r.Manifest().Config)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Acknowledge(held.Revision, true); err != nil {
		t.Fatal(err)
	}
	unknown := receiveResult(t, pending)
	if unknown.Err != nil || unknown.Manifest != nil || len(unknown.Effects) != 0 {
		t.Fatalf("unknown typed cleanup was rejected by unrelated publication: %+v", unknown)
	}
	result := submitManagerCommand(t, r, "alive", "")
	if result.Err != nil || len(result.Effects) != 1 || result.Effects[0].Argument != "still running" {
		t.Fatalf("unknown no-reply control broke actor dispatch: %+v", result)
	}
}

// TestDiscardedDeferredResumeWakesIdleMaintenance settles original authority without another submitted callback.
func TestDiscardedDeferredResumeWakesIdleMaintenance(t *testing.T) {
	e, original, _ := deferredFixture(t)
	r := deferredActor(t, e)
	select {
	case <-e.invocations.settled:
	case <-time.After(3 * time.Second):
		t.Fatal("initial native start did not release its notice capacity")
	}
	callback := e.L.NewFunction(func(*lua.LState) int { return 0 })
	id, err := e.stageDeferred(original.ID, callback, callback)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.resumeDeferred(id); err != nil {
		t.Fatal(err)
	}
	r.DiscardScheduled([]string{"invalid", "lua.cleanup." + e.invocations.prefix + ".1"})
	if len(e.invocations.settled) != 0 {
		t.Fatal("invalid schedule discard woke maintenance")
	}

	r.DiscardScheduled([]string{id})
	select {
	case <-e.invocations.settled:
	case <-time.After(3 * time.Second):
		t.Fatal("abandoned resume did not wake idle maintenance")
	}
	if !r.InvocationValid(original.ID) {
		t.Fatal("host discard ran native settlement outside the actor")
	}
	r.discardScheduled(e)
	e.maintainDeferred()
	start := receiveInvocationNotice(t, e.invocations)
	if start.Delivery != InvocationCleanup || e.scheduled[start.ID].deferred.reason != "canceled" || r.InvocationValid(original.ID) {
		t.Fatal("actor maintenance did not settle and convert abandoned resume")
	}
}
