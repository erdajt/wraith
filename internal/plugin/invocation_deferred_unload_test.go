package plugin

import (
	"context"
	"fmt"
	"testing"
)

// TestDeferredCreatorRetirementFollowsPublication keeps a separate provider alive until acceptance.
func TestDeferredCreatorRetirementFollowsPublication(t *testing.T) {
	for _, queued := range []bool{false, true} {
		for _, accepted := range []bool{false, true} {
			for _, canceled := range []bool{false, true} {
				t.Run(fmt.Sprintf("queued=%t/accept=%t/cancel=%t", queued, accepted, canceled), func(t *testing.T) {
					e, original, start := deferredFixture(t)
					r := deferredActor(t, e)
					creator := e.owner
					if creator == start.Binding.Owner {
						t.Fatal("fixture must separate creator and provider lifetimes")
					}
					id, err := e.stageDeferred(original.ID, deferredFunction(t, e, `return function()
	error("retired callback")
end`), nil)
					if err != nil {
						t.Fatal(err)
					}
					lease := e.scheduled[id].deferred.lease
					surfaces := e.surfaces
					if queued {
						if _, err := e.resumeDeferred(id); err != nil {
							t.Fatal(err)
						}
					}
					e.owner = "config"
					callback := e.callback(e.L, deferredFunction(t, e, `return function()
	wraith.plugins.unload("creator")
end`))
					result := invokeDeferredRequest(t, e, r, callback, "", nil)
					if result.Err != nil || result.Manifest == nil || e.scheduled[id].deferred.phase != deferredCanceling {
						t.Fatalf("creator retirement did not stage cleanup debt: %+v", result)
					}
					publishDeferredResult(t, e, r, accepted, func() {
						if !r.InvocationValid(original.ID) || !surfaces.OwnerValid(creator, lease) {
							t.Error("staged retirement revoked accepted native authority")
						}
						if canceled {
							r.AbortInvocation(original.ID, context.Canceled)
						}
					})
					if r.InvocationValid(original.ID) != (!accepted && !canceled) || e.surfaces.OwnerValid(creator, lease) == accepted {
						t.Fatal("creator retirement ignored the publication decision")
					}
					phase := deferredHeld
					if accepted {
						phase = deferredCanceling
					} else if queued {
						phase = deferredQueued
					}
					entry, exists := e.scheduled[id]
					if !exists || entry.deferred.phase != phase || entry.owner != creator || entry.deferred.start.Binding != start.Binding {
						t.Fatal("retirement lost the original creator or provider cleanup debt")
					}
					if !accepted {
						return
					}
					e.L.SetContext(t.Context())
					if err := e.L.DoString(`wraith.plugins.load("creator")`); err != nil {
						t.Fatal(err)
					}
					e.owner = e.packages["creator"].owner
					if e.owner == creator {
						t.Fatal("reload reused a retired creator identity")
					}
					resumed, err := e.resumeDeferred(id)
					if err != nil || resumed || e.scheduled[id].deferred.phase != deferredCanceling {
						t.Fatalf("replacement creator revived old work: %t %v", resumed, err)
					}
				})
			}
		}
	}
}

// TestDeferredRetirementRemovesNewResumeReceipt prevents a same-transaction receipt escaping unload.
func TestDeferredRetirementRemovesNewResumeReceipt(t *testing.T) {
	e, original, _ := deferredFixture(t)
	installDeferredTestAdapters(e)
	id, err := e.stageDeferred(original.ID, deferredFunction(t, e, `return function() end`), nil)
	if err != nil {
		t.Fatal(err)
	}
	e.packages["creator"].module.RawSetString("resume", deferredFunction(t, e, fmt.Sprintf(`return function()
	assert(resume_private(%q))
end`, id)))
	e.owner = "config"
	callback := e.callback(e.L, deferredFunction(t, e, `return function()
	wraith.plugins.call("creator", "resume")
	wraith.plugins.unload("creator")
	wraith.notify("retired")
end`))
	r := deferredActor(t, e)
	result := invokeDeferredRequest(t, e, r, callback, "", nil)
	if result.Err != nil || result.Manifest == nil || len(result.Effects) != 1 || result.Effects[0].Name != "notify" || e.scheduled[id].deferred.phase != deferredCanceling {
		t.Fatalf("unload retained a runnable receipt: %+v", result)
	}
	publishDeferredResult(t, e, r, true, nil)
	if r.InvocationValid(original.ID) || e.scheduled[id].deferred.phase != deferredCanceling {
		t.Fatal("accepted retirement did not settle its separate provider request")
	}
}

// TestDeferredProviderRetirementRetainsCreatorDebt covers the original provider's independent lifetime.
func TestDeferredProviderRetirementRetainsCreatorDebt(t *testing.T) {
	for _, accepted := range []bool{false, true} {
		t.Run(fmt.Sprintf("accept=%t", accepted), func(t *testing.T) {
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
			id, err := e.stageDeferred(original.ID, deferredFunction(t, e, `return function() end`), nil)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := e.resumeDeferred(id); err != nil {
				t.Fatal(err)
			}
			creator := e.scheduled[id]
			e.owner = "config"
			callback := e.callback(e.L, deferredFunction(t, e, `return function()
	wraith.plugins.unload("owned_provider")
end`))
			result := invokeDeferredRequest(t, e, r, callback, "", nil)
			if result.Err != nil || result.Manifest == nil {
				t.Fatalf("provider retirement: %+v", result)
			}
			publishDeferredResult(t, e, r, accepted, func() {
				if !r.InvocationValid(original.ID) {
					t.Error("provider retirement settled before acknowledgment")
				}
			})
			r.discardScheduled(e)
			if r.InvocationValid(original.ID) == accepted || !e.surfaces.OwnerValid(creator.owner, creator.deferred.lease) || e.scheduled[id].deferred.phase != deferredQueued {
				t.Fatal("provider retirement lost live creator debt or ignored publication")
			}
		})
	}
}
