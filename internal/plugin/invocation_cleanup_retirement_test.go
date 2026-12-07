package plugin

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// TestCleanupRetirementSeparatesCreatorAndProvider preserves cleanup only for a surviving creator.
func TestCleanupRetirementSeparatesCreatorAndProvider(t *testing.T) {
	for _, target := range []string{"creator", "issued creator", "owned_provider"} {
		for _, accepted := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/accept=%t", target, accepted), func(t *testing.T) {
				e, _, _ := deferredFixture(t)
				e.owner = "config"
				if err := e.L.DoString(`package.preload.owned_provider = function()
	return {
		setup = function()
			wraith.providers.register("owned", {
				models = function() end,
				show = function() end,
				chat = function() end,
			})
		end,
	}
end
wraith.plugins.load("owned_provider")`); err != nil {
					t.Fatal(err)
				}

				r := deferredActor(t, e)
				var binding InvocationBinding
				for _, provider := range e.manifest.Providers {
					if provider.Name == "owned" {
						binding = InvocationBinding{"provider", provider.Name, "chat", provider.Owner, provider.Lease, provider.Chat, provider.Revision}
					}
				}
				original, err := r.BeginInvocation(t.Context(), InvocationRequest{Binding: binding, Data: []byte(`null`)})
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(original.Close)

				e.owner, e.invocationID = e.packages["creator"].owner, original.ID
				cleanup := deferredFunction(t, e, `return function()
	error("retirement maintenance must not enter Lua")
end`)
				id, err := e.stageDeferred(original.ID, deferredFunction(t, e, `return function() end`), cleanup)
				if err != nil {
					t.Fatal(err)
				}
				creator := e.scheduled[id]
				cleanupID := strings.Replace(id, "lua.schedule.", "lua.cleanup.", 1)
				issued := target == "issued creator"
				if issued {
					if err := e.invocations.finish(original.ID, nil, nil); err != nil {
						t.Fatal(err)
					}
					e.maintainDeferred()
				}

				name := target
				if issued {
					name = "creator"
				}
				e.owner = "config"
				callback := e.callback(e.L, deferredFunction(t, e, fmt.Sprintf(`return function()
	wraith.plugins.unload(%q)
end`, name)))
				result := invokeDeferredRequest(t, e, r, callback, "", nil)
				if result.Err != nil || result.Manifest == nil {
					t.Fatalf("retirement failed to stage: %+v", result)
				}
				before := e.cloneScheduler()
				e.maintainDeferred()
				if !reflect.DeepEqual(e.schedulerState, before) {
					t.Fatal("unpublished retirement discarded cleanup")
				}

				publishDeferredResult(t, e, r, accepted, func() {
					if !r.surfaces.OwnerValid(creator.owner, creator.deferred.lease) {
						t.Error("unpublished retirement revoked the creator")
					}
				})
				e.maintainDeferred()

				wantCleanup := issued && !accepted || target == "owned_provider" && accepted
				entry, exists := e.scheduled[cleanupID]
				if exists != wantCleanup {
					t.Fatal("retirement kept the wrong cleanup obligation")
				}
				if wantCleanup {
					wantReason := "released"
					if issued {
						wantReason = "completed"
					}
					if entry.deferred.reason != wantReason || entry.owner != creator.owner || !r.surfaces.OwnerValid(entry.owner, entry.deferred.lease) {
						t.Fatal("retirement lost cleanup reason or live creator identity")
					}
				}
				_, held := e.scheduled[id]
				if held != (!issued && !accepted) {
					t.Fatal("retirement lost rejected work or retained accepted terminal work")
				}

				r.invocations.mu.Lock()
				pending := false
				for _, notice := range r.invocations.startQueue {
					pending = pending || notice.Delivery == InvocationCleanup && notice.ID == cleanupID
				}
				r.invocations.mu.Unlock()
				if pending != wantCleanup {
					t.Fatal("retirement removed a rejected notice or retained a retired creator notice")
				}
			})
		}
	}
}
