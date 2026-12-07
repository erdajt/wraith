package plugin

import (
	"reflect"
	"testing"
)

// TestCompletionResumeWrongRolesSettleNothing keeps the stale check behind the receipt's role checks.
// every slot here belongs to an invalidated request, so a receipt that reached the check would settle it.
func TestCompletionResumeWrongRolesSettleNothing(t *testing.T) {
	for _, role := range []string{"held", "canceling", "cleanup", "event", "resource", "command"} {
		t.Run(role, func(t *testing.T) {
			h := heldCompletionFixture(t)
			e, r := h.e, h.r
			if role != "held" {
				acceptCompletionCommand(t, e, r, "queue", h.producer.ID)
			}
			acceptCompletionCommand(t, e, r, "cover", "")
			if _, invalidated, ok := r.invocations.completionQuery(h.call.ID); !invalidated || !ok || !r.InvocationValid(h.call.ID) {
				t.Fatal("fixture did not shield an invalidated request")
			}

			receipt := request{callback: h.handle, data: []byte(`{}`), config: e.manifest.Config, invocationID: h.producer.ID}
			slot := e.scheduled[h.handle]
			if accepted := slot.deferred.phase; (accepted == deferredHeld) != (role == "held") || accepted != deferredHeld && accepted != deferredQueued {
				t.Fatalf("fixture accepted the wrong phase: %+v", slot.deferred)
			}
			switch role {
			case "canceling":
				slot.deferred.phase = deferredCanceling
			case "cleanup":
				slot.deferred.phase = deferredCleanup
			case "event":
				receipt.event = "ready"
			case "resource":
				receipt.resource = &ResourceEvent{}
			case "command":
				receipt.command = &CommandCall{}
			}
			e.scheduled[h.handle] = slot
			before := e.cloneScheduler()

			result := e.invoke(t.Context(), receipt)
			if result.Err != nil || result.Manifest != nil || len(result.Effects) != 0 || result.Invocation != h.producer.ID {
				t.Fatalf("wrong-role receipt was not a silent refusal: %+v", result)
			}
			if !r.InvocationValid(h.call.ID) || !r.InvocationValid(h.producer.ID) || !reflect.DeepEqual(e.cloneScheduler(), before) {
				t.Fatal("wrong-role receipt settled a request or changed the scheduler")
			}
			if luaCount(e, "continuation_runs") != 0 || luaCount(e, "completer_runs") != 1 || e.rollback != nil {
				t.Fatal("wrong-role receipt entered lua or staged a registry")
			}

			// the same slot under its own role is still stale, so only the role check protected it above.
			if slot.deferred.phase != deferredQueued {
				return
			}
			result = invokeDeferredRequest(t, e, r, h.handle, h.producer.ID, nil)
			if result.Err != nil || result.Invocation != h.call.ID || luaCount(e, "continuation_runs") != 0 {
				t.Fatalf("genuine receipt did not refuse the stale request: %+v", result)
			}
			if event := receiveCompletionTerminal(t, h.call); event.Error != errCompletionStale.Error() || !reflect.DeepEqual(e.cloneScheduler(), before) {
				t.Fatalf("genuine receipt did not settle the stale request in place: %+v", event)
			}
		})
	}
}
