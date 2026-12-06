package plugin

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// TestCompletionResumeSettlesStaleContinuation dispatches a queued receipt after its request lost authority.
// restoring the original catalog must not revive it, because the invalidation is sticky.
func TestCompletionResumeSettlesStaleContinuation(t *testing.T) {
	for _, restored := range []bool{false, true} {
		t.Run(fmt.Sprint(restored), func(t *testing.T) {
			h := heldCompletionFixture(t)
			e, r := h.e, h.r
			acceptCompletionCommand(t, e, r, "queue", h.producer.ID)
			acceptCompletionCommand(t, e, r, "cover", "")
			if restored {
				acceptCompletionCommand(t, e, r, "uncover", "")
			}
			if h.request.Completion.matchesCommand(r.Manifest()) != restored || !r.InvocationValid(h.call.ID) {
				t.Fatal("fixture did not shield the request beside the expected catalog")
			}
			if _, invalidated, ok := r.invocations.completionQuery(h.call.ID); !invalidated || !ok {
				t.Fatal("accepted mismatch did not flag the shielded request")
			}
			before := e.cloneScheduler()

			result := invokeDeferredRequest(t, e, r, h.handle, h.producer.ID, nil)
			if result.Err != nil || result.Manifest != nil || len(result.Effects) != 0 || result.Invocation != h.call.ID {
				t.Fatalf("stale receipt was not a silent refusal for its own request: %+v", result)
			}
			if event := receiveCompletionTerminal(t, h.call); event.Error != errCompletionStale.Error() || len(event.Data) != 0 {
				t.Fatalf("stale receipt did not settle its request: %+v", event)
			}
			if luaCount(e, "continuation_runs") != 0 || luaCount(e, "completer_runs") != 1 || luaCount(e, "replacement_runs") != 0 {
				t.Fatal("stale receipt entered lua")
			}
			if e.scheduled[h.handle].deferred.phase != deferredQueued || !reflect.DeepEqual(e.cloneScheduler(), before) || e.rollback != nil {
				t.Fatal("stale receipt consumed the slot its cleanup still needs")
			}
			if !r.InvocationValid(h.producer.ID) || len(r.queue) != 0 || len(r.waiting) != 0 {
				t.Fatal("stale receipt settled its producer or queued work")
			}

			// the settled request now stops a repeated receipt at the liveness check.
			duplicate := invokeDeferredRequest(t, e, r, h.handle, h.producer.ID, nil)
			if duplicate.Err != nil || len(duplicate.Effects) != 0 || duplicate.Invocation != h.call.ID || luaCount(e, "continuation_runs") != 0 {
				t.Fatalf("repeated receipt ran or failed: %+v", duplicate)
			}
			if !reflect.DeepEqual(e.cloneScheduler(), before) || !r.InvocationValid(h.producer.ID) {
				t.Fatal("repeated receipt changed retained work")
			}
		})
	}
}

// TestCompletionResumeStaleSlotBecomesCleanupDebt follows the retained slot through the maintenance serve would run.
func TestCompletionResumeStaleSlotBecomesCleanupDebt(t *testing.T) {
	h := heldCompletionFixture(t)
	e, r := h.e, h.r
	acceptCompletionCommand(t, e, r, "queue", h.producer.ID)
	acceptCompletionCommand(t, e, r, "cover", "")
	if result := invokeDeferredRequest(t, e, r, h.handle, h.producer.ID, nil); result.Err != nil || r.InvocationValid(h.call.ID) {
		t.Fatalf("stale receipt did not settle its request: %+v", result)
	}
	pending := func() int {
		r.invocations.mu.Lock()
		defer r.invocations.mu.Unlock()
		return len(r.invocations.startQueue)
	}
	if pending() != 0 || luaText(e, "cleanup_reasons") != "" {
		t.Fatal("cleanup was issued before maintenance")
	}

	r.discardScheduled(e)
	e.maintainDeferred()
	cleanup := "lua.cleanup." + strings.TrimPrefix(h.handle, "lua.schedule.")
	if slot := e.scheduled[cleanup]; len(e.scheduled) != 1 || slot.deferred.phase != deferredCleanup || slot.deferred.reason != "failed" {
		t.Fatalf("maintenance did not convert the stale slot: %+v", e.scheduled)
	}
	notice := receiveInvocationNotice(t, r.invocations)
	if notice.Delivery != InvocationCleanup || notice.ID != cleanup {
		t.Fatalf("maintenance issued the wrong notice: %+v", notice)
	}

	result := invokeCleanupNotice(t, e, r, notice, nil, nil)
	if result.Err != nil || result.Invocation != "" || luaText(e, "cleanup_reasons") != "failed;" {
		t.Fatalf("cleanup did not run once with the failure reason: %+v, %q", result, luaText(e, "cleanup_reasons"))
	}
	if pending() != 0 || len(e.scheduled) != 0 || e.generations[h.call.ID] != 0 {
		t.Fatal("cleanup dispatch left a notice or a scheduler entry")
	}

	duplicate := invokeDeferredRequest(t, e, r, h.handle, h.producer.ID, nil)
	if duplicate.Err != nil || len(duplicate.Effects) != 0 || duplicate.Invocation != h.producer.ID {
		t.Fatalf("receipt for a consumed slot ran or failed: %+v", duplicate)
	}
	if again := invokeCleanupNotice(t, e, r, notice, nil, nil); again.Err != nil || len(again.Effects) != 0 {
		t.Fatalf("repeated cleanup notice ran or failed: %+v", again)
	}
	r.discardScheduled(e)
	e.maintainDeferred()
	if luaText(e, "cleanup_reasons") != "failed;" || luaCount(e, "continuation_runs") != 0 || pending() != 0 || len(e.scheduled) != 0 {
		t.Fatal("repeated dispatch settled more work")
	}
	if !r.InvocationValid(h.producer.ID) || len(r.queue) != 0 || len(r.waiting) != 0 {
		t.Fatal("cleanup settled its producer or queued work")
	}
}

// TestCompletionResumeKeepsSlotWithoutCompletionRecord leaves a receipt unconsumed when no completion backs it.
func TestCompletionResumeKeepsSlotWithoutCompletionRecord(t *testing.T) {
	t.Run("released", func(t *testing.T) {
		h := heldCompletionFixture(t)
		e, r := h.e, h.r
		acceptCompletionCommand(t, e, r, "queue", h.producer.ID)
		h.call.Close()
		if _, _, ok := r.invocations.completionQuery(h.call.ID); ok {
			t.Fatal("released request kept its record")
		}
		before := e.cloneScheduler()

		result := invokeDeferredRequest(t, e, r, h.handle, h.producer.ID, nil)
		if result.Err != nil || len(result.Effects) != 0 || result.Invocation != h.call.ID || luaCount(e, "continuation_runs") != 0 {
			t.Fatalf("receipt for a released request ran or failed: %+v", result)
		}
		if e.scheduled[h.handle].deferred.phase != deferredQueued || !reflect.DeepEqual(e.cloneScheduler(), before) || !r.InvocationValid(h.producer.ID) {
			t.Fatal("receipt for a released request consumed its slot")
		}
	})

	// the liveness check hides a missing record from a sequential test, so this slot's retained start is
	// forged to claim a completion that its live provider record does not have.
	t.Run("unbacked", func(t *testing.T) {
		e, r, request := completionActorFixture(t, countingCompleter, overlayCommands)
		producer, _ := beginTestInvocation(t, r, `{}`)
		acceptCompletionCommand(t, e, r, "hold", producer.ID)
		acceptCompletionCommand(t, e, r, "queue", producer.ID)
		handle := luaText(e, "held_handle")
		genuine := e.scheduled[handle]
		forged := genuine
		forged.deferred.start.Completion = request.Completion
		e.scheduled[handle] = forged
		before := e.cloneScheduler()

		result := invokeDeferredRequest(t, e, r, handle, producer.ID, nil)
		if result.Err != nil || len(result.Effects) != 0 || result.Invocation != producer.ID || luaCount(e, "continuation_runs") != 0 {
			t.Fatalf("unbacked completion slot ran or failed: %+v", result)
		}
		if !reflect.DeepEqual(e.cloneScheduler(), before) || !r.InvocationValid(producer.ID) {
			t.Fatal("unbacked completion slot was consumed or settled its request")
		}

		e.scheduled[handle] = genuine
		result = invokeDeferredRequest(t, e, r, handle, producer.ID, nil)
		if _, exists := e.scheduled[handle]; exists || result.Err != nil || luaCount(e, "continuation_runs") != 1 {
			t.Fatalf("fixture slot was not otherwise runnable: %+v", result)
		}
	})
}
