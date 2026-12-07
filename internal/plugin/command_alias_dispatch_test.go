package plugin

import (
	"fmt"
	"strings"
	"testing"
)

// commandAliasReceiver uses live engine ownership to test admission separately from the serve loop.
func commandAliasReceiver(t *testing.T, e *engine) *Runtime {
	t.Helper()
	return &Runtime{
		ctx: t.Context(), manifest: cloneManifest(e.manifest), surfaces: e.surfaces, invocations: e.invocations,
		queue: make(chan request, 128), pending: map[string]request{}, waiting: map[*completion]struct{}{},
	}
}

// TestAliasDispatchRejectsStolenLookup checks the spelling's owner even when its old canonical callback remains live.
func TestAliasDispatchRejectsStolenLookup(t *testing.T) {
	for _, managed := range []bool{false, true} {
		t.Run(fmt.Sprint(managed), func(t *testing.T) {
			e := commandProjectionFixture(t)
			if err := e.L.DoString(`
wraith.providers.register("custom", { models = function() end, show = function() end, chat = function() end })
wraith.commands.create("probe", function(ctx)
	assert(ctx.command.name == "probe" and ctx.command.typed_name == "Probe")
	wraith.notify(ctx.argument)
end)
package.preload.claimant = function()
	return {
		setup = function()
			wraith.commands.create("other", function()
				error("wrong target")
			end)
		end,
	}
end
`); err != nil {
				t.Fatal(err)
			}
			attachCommandAliases(t, e, "probe", "Probe")
			r := commandAliasReceiver(t, e)
			id := ""
			if managed {
				invocation, _ := beginTestInvocation(t, r, "null")
				id = invocation.ID
			}
			entry, _ := e.manifest.LookupCommand("Probe")
			call := CommandCall{Binding: entry.Binding, Argument: " \t'opaque\nλ  ", TypedName: "Probe", Origin: "slash", SourceOrigin: "slash"}
			if _, err := r.SubmitCommand(call, nil, e.manifest.Config, id); err != nil {
				t.Fatal(err)
			}
			req := <-r.queue
			result := e.invoke(t.Context(), req)
			if result.Err != nil || len(result.Effects) != 1 || result.Effects[0].Argument != call.Argument {
				t.Fatalf("exact alias failed to dispatch: %+v", result)
			}
			if _, err := r.SubmitCommand(call, nil, e.manifest.Config, id); err != nil {
				t.Fatal(err)
			}
			req = <-r.queue
			e.L.SetContext(t.Context())
			if err := e.L.DoString(`wraith.plugins.load("claimant")`); err != nil {
				t.Fatal(err)
			}
			attachCommandAliases(t, e, "other", "Probe")
			canonical, ok := e.manifest.LookupCommand("probe")
			if !ok || canonical.Binding.Callback != call.Binding.Callback {
				t.Fatal("fixture hid the canonical callback instead of stealing only its alias")
			}
			result = e.invoke(t.Context(), req)
			if result.Err == nil || !strings.Contains(result.Err.Error(), "command definition changed") || len(result.Effects) != 0 {
				t.Fatalf("stolen alias executed queued callback: %+v", result)
			}
			if managed && r.InvocationValid(id) {
				t.Fatal("stale lookup left its managed invocation active")
			}

			r.manifest = cloneManifest(e.manifest)
			if queued, err := r.SubmitCommand(call, nil, e.manifest.Config, ""); err == nil || queued != nil || len(r.queue) != 0 {
				t.Fatal("stolen alias passed accepted-manifest admission")
			}
			call.Binding, call.TypedName = canonical.Binding, "probe"
			if _, err := r.SubmitCommand(call, nil, e.manifest.Config, ""); err != nil {
				t.Fatalf("alias theft invalidated unchanged canonical destination: %v", err)
			}
		})
	}
}

// TestAliasDispatchArgumentBoundary applies plugin transport limits to the original alias suffix.
func TestAliasDispatchArgumentBoundary(t *testing.T) {
	e := commandProjectionFixture(t)
	if err := e.L.DoString(`
wraith.commands.create("probe", function(ctx)
	wraith.notify(tostring(#ctx.argument))
end)
`); err != nil {
		t.Fatal(err)
	}
	attachCommandAliases(t, e, "probe", "Probe")
	r := commandAliasReceiver(t, e)
	entry, _ := e.manifest.LookupCommand("Probe")
	call := CommandCall{Binding: entry.Binding, TypedName: "Probe", Origin: "action", SourceOrigin: "action"}
	for _, argument := range []string{strings.Repeat("x", 8193), "invalid\xff"} {
		call.Argument = argument
		if _, err := r.SubmitCommand(call, nil, e.manifest.Config, ""); err == nil || len(r.queue) != 0 {
			t.Fatal("invalid alias argument reached the queue")
		}
	}
	call.Argument = strings.Repeat("λ", 4096)
	if _, err := r.SubmitCommand(call, nil, e.manifest.Config, ""); err != nil {
		t.Fatal(err)
	}
	result := e.invoke(t.Context(), <-r.queue)
	if result.Err != nil || len(result.Effects) != 1 || result.Effects[0].Argument != "8192" {
		t.Fatalf("valid boundary alias argument changed: %+v", result)
	}
}
