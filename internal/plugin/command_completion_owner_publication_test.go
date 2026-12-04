package plugin

import (
	"fmt"
	"testing"
)

// TestCompletionPublicationSeparatesCreatorAndCommandRetirement preserves each accepted owner lifetime independently.
func TestCompletionPublicationSeparatesCreatorAndCommandRetirement(t *testing.T) {
	for _, retired := range []string{"creator", "command"} {
		for _, queued := range []bool{false, true} {
			for _, accepted := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/queued=%t/accepted=%t", retired, queued, accepted), func(t *testing.T) {
					e, _, request := nativeCompletionFixture(t)
					if err := e.L.DoString(`
package.preload.completion_owner = function()
	return {
		setup = function()
			register_pair("probe", function() end, function()
				return {}
			end, true)
		end,
	}
end
package.preload.continuation_creator = function()
	return {
		setup = function() end,
		hold = function(id)
			owner_handle = wraith.invocation.defer(id, function()
				error("retired continuation executed")
			end)
		end,
		queue = function()
			assert(wraith.invocation.resume(owner_handle))
		end,
	}
end
wraith.plugins.load("completion_owner")
wraith.plugins.load("continuation_creator")
wraith.commands.create("ownerhold", function(ctx)
	wraith.plugins.call("continuation_creator", "hold", ctx.invocation.id)
end)
wraith.commands.create("ownerqueue", function()
	wraith.plugins.call("continuation_creator", "queue")
end)
wraith.commands.create("retirecreator", function()
	wraith.plugins.unload("continuation_creator")
end)
wraith.commands.create("retirecommand", function()
	wraith.plugins.unload("completion_owner")
end)
`); err != nil {
						t.Fatal(err)
					}
					entry, ok := e.manifest.LookupCommand("probe")
					if !ok {
						t.Fatal("owned completion was not registered")
					}
					request.Completion.Binding, request.Completion.Callback = entry.Binding, entry.Complete
					request.Binding = InvocationBinding{"completion", "probe", "complete", entry.Binding.Owner, entry.Binding.Lease, entry.Complete, 0}
					e.acceptExtensions()
					r := deferredActor(t, e)
					call, err := r.BeginInvocation(t.Context(), request)
					if err != nil {
						t.Fatal(err)
					}
					defer call.Close()

					stageCompletionPublication(t, e, r, "ownerhold", call.ID)
					publishDeferredResult(t, e, r, true, nil)
					handle := e.L.GetGlobal("owner_handle").String()
					reservation, found := e.scheduled[handle]
					if !found || reservation.owner == request.Binding.Owner || reservation.deferred.phase != deferredHeld {
						t.Fatal("fixture did not retain an independent continuation creator")
					}
					phase := deferredHeld
					if queued {
						stageCompletionPublication(t, e, r, "ownerqueue", "")
						publishDeferredResult(t, e, r, true, nil)
						phase = deferredQueued
					}

					stageCompletionPublication(t, e, r, "retire"+retired, "")
					publishDeferredResult(t, e, r, accepted, func() {
						if !r.InvocationValid(call.ID) || !r.CompletionValid(call.ID, *request.Completion) ||
							!r.surfaces.OwnerValid(reservation.owner, reservation.deferred.lease) ||
							!r.surfaces.OwnerValid(request.Binding.Owner, request.Binding.Lease) {
							t.Error("pending owner retirement changed accepted native authority")
						}
					})
					if r.InvocationValid(call.ID) == accepted {
						t.Fatal("owner retirement ignored the publication decision")
					}
					creatorLive := r.surfaces.OwnerValid(reservation.owner, reservation.deferred.lease)
					commandLive := r.surfaces.OwnerValid(request.Binding.Owner, request.Binding.Lease)
					if creatorLive != (!accepted || retired != "creator") || commandLive != (!accepted || retired != "command") {
						t.Fatal("retirement revoked the wrong owner lifetime")
					}
					if accepted && retired == "creator" {
						phase = deferredCanceling
					}
					debt, exists := e.scheduled[handle]
					if !exists || debt.deferred.phase != phase || debt.owner != reservation.owner || debt.deferred.start.Binding != request.Binding {
						t.Fatal("publication lost the original continuation cleanup debt")
					}
					if r.CompletionValid(call.ID, *request.Completion) != commandLive {
						t.Fatal("creator retirement confused current diagnostics with command authority")
					}
					if accepted {
						event := receiveCompletionTerminal(t, call)
						reason := "released"
						if retired == "creator" {
							reason = "canceled"
						}
						if live, got := r.invocations.settlement(call.ID); live || got != reason || event.Error == "" || len(event.Data) != 0 {
							t.Fatalf("owner retirement changed the native outcome: %t/%q, %+v", live, got, event)
						}
					}
				})
			}
		}
	}
}
