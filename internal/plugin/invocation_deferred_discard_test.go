package plugin

import (
	"bytes"
	"context"
	"encoding/json"
	"maps"
	"reflect"
	"testing"
)

// TestDeferredDiscardPreservesCleanupDebt distinguishes accepted receipts from non-runnable tokens.
func TestDeferredDiscardPreservesCleanupDebt(t *testing.T) {
	for _, phase := range []deferredPhase{deferredHeld, deferredQueued, deferredCanceling, deferredCleanup} {
		t.Run(map[deferredPhase]string{deferredHeld: "held", deferredQueued: "queued", deferredCanceling: "canceling", deferredCleanup: "cleanup"}[phase], func(t *testing.T) {
			e, original, start := deferredFixture(t)
			r := deferredActor(t, e)
			id, err := e.stageDeferred(original.ID, deferredFunction(t, e, `return function()
	error("must not execute")
end`), nil)
			if err != nil {
				t.Fatal(err)
			}
			producer, err := e.invocations.begin(t.Context(), InvocationRequest{Binding: start.Binding, Data: json.RawMessage(`null`)})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(producer.Close)
			e.invocationID = producer.ID
			if phase != deferredHeld {
				if _, err := e.resumeDeferred(id); err != nil {
					t.Fatal(err)
				}
			}
			entry := e.scheduled[id]
			entry.deferred.phase = phase
			e.scheduled[id] = entry
			before := e.cloneScheduler()
			r.DiscardScheduled([]string{id})
			r.discardScheduled(e)
			if !r.InvocationValid(producer.ID) || len(e.scheduled) != 1 || e.generations[original.ID] != 1 {
				t.Fatal("discard changed producer authority or freed cleanup debt")
			}
			if phase != deferredQueued {
				if !r.InvocationValid(original.ID) || !reflect.DeepEqual(e.schedulerState, before) {
					t.Fatal("non-runnable token settled or consumed its original request")
				}
				return
			}
			if r.InvocationValid(original.ID) || e.scheduled[id].deferred.phase != deferredCanceling || len(e.effects) != 0 {
				t.Fatal("abandoned accepted receipt retained authority or a runnable effect")
			}
		})
	}
}

// TestDeferredDiscardWaitsForPublication keeps staging from canceling accepted native authority.
func TestDeferredDiscardWaitsForPublication(t *testing.T) {
	for _, change := range []string{"birth", "resume", "cancel", "rollback only", "accept resume"} {
		t.Run(change, func(t *testing.T) {
			e, call, _ := deferredFixture(t)
			r := deferredActor(t, e)
			before := e.captureRegistry()
			id, err := e.stageDeferred(call.ID, deferredFunction(t, e, `return function() end`), nil)
			if err != nil {
				t.Fatal(err)
			}
			if change != "birth" {
				before = e.captureRegistry()
			}
			if _, err := e.resumeDeferred(id); err != nil {
				t.Fatal(err)
			}
			if change == "cancel" || change == "rollback only" {
				before = e.captureRegistry()
				if change == "cancel" {
					if _, err := e.cancelDeferred(id); err != nil {
						t.Fatal(err)
					}
				} else {
					delete(e.scheduled, id)
				}
			}
			e.rollback = &before
			staged, prior := e.cloneScheduler(), e.rollback.schedulerState
			prior.scheduled = maps.Clone(prior.scheduled)
			prior.generations = maps.Clone(prior.generations)
			for id, entry := range prior.scheduled {
				entry.deferred.start.Data = bytes.Clone(entry.deferred.start.Data)
				prior.scheduled[id] = entry
			}
			r.DiscardScheduled([]string{id})
			r.discardScheduled(e)
			if !r.InvocationValid(call.ID) || !r.discarded[id] || !reflect.DeepEqual(e.schedulerState, staged) || !reflect.DeepEqual(e.rollback.schedulerState, prior) {
				t.Fatal("pending publication lost the deferred receipt or changed either snapshot")
			}
			if change == "accept resume" {
				e.rollback = nil
			} else {
				e.restoreRegistry(before)
			}
			r.discardScheduled(e)
			settled := change == "cancel" || change == "rollback only" || change == "accept resume"
			if r.InvocationValid(call.ID) == settled || len(r.discarded) != 0 {
				t.Fatal("receipt did not follow the accepted scheduler snapshot")
			}
			if settled && e.scheduled[id].deferred.phase != deferredCanceling {
				t.Fatal("settled accepted receipt lost its cleanup obligation")
			}
			if change == "birth" && len(e.scheduled) != 0 {
				t.Fatal("rejected birth left a scheduler obligation")
			}
			if change == "resume" && e.scheduled[id].deferred.phase != deferredHeld {
				t.Fatal("unaccepted receipt consumed the restored hold")
			}
		})
	}
}

// TestDeferredTerminalPruningKeepsDebtAndPrunesOrdinaryWork preserves the existing scheduler behavior.
func TestDeferredTerminalPruningKeepsDebtAndPrunesOrdinaryWork(t *testing.T) {
	e, call, _ := deferredFixture(t)
	r := deferredActor(t, e)
	id, err := e.stageDeferred(call.ID, deferredFunction(t, e, `return function() end`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.resumeDeferred(id); err != nil {
		t.Fatal(err)
	}
	if err := e.L.DoString(`wraith.schedule(function() end)`); err != nil {
		t.Fatal(err)
	}
	before := e.captureRegistry()
	e.rollback = &before
	r.AbortInvocation(call.ID, context.Canceled)
	r.discardScheduled(e)
	for _, state := range []schedulerState{e.schedulerState, e.rollback.schedulerState} {
		if len(state.scheduled) != 1 || state.scheduled[id].deferred.phase != deferredQueued {
			t.Fatal("ordinary pruning consumed deferred cleanup debt or retained canceled ordinary work")
		}
	}
}
