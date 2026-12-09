package plugin

import (
	"reflect"
	"testing"
)

// TestPublicAliasUnloadRestoresAcceptedClaims publishes previous aliases and native fallback only after acknowledgment.
func TestPublicAliasUnloadRestoresAcceptedClaims(t *testing.T) {
	r := openNativeAliasRuntime(t, `
wraith.commands.create("probe", function()
	wraith.notify("original")
end, "original", { aliases = { "Probe", "q" }, bang = true, replace = true })
package.preload.claimant = function()
	return {
		setup = function()
			wraith.commands.create("other", function()
				wraith.notify("claimant")
			end, "claimant", { aliases = { "Probe", "q", "q!" }, replace = true })
		end,
	}
end
wraith.plugins.load("claimant")
local metadata = wraith.commands.get("probe")
assert(#metadata.aliases == 2 and #metadata.visible_aliases == 0)
wraith.commands.create("unload", function()
	wraith.plugins.unload("claimant")
	local current = wraith.commands.get("Probe")
	assert(current.name == "probe" and #current.visible_aliases == 2)
	assert(wraith.commands.get("q!").aliases == nil)
end)
`)
	initial := r.Manifest()
	canonical, _ := initial.LookupCommand("probe")
	claimant, _ := initial.LookupCommand("Probe")
	for _, accepted := range []bool{false, true} {
		m := r.Manifest()
		unload, _ := m.LookupCommand("unload")
		pending, err := r.Submit(unload.Binding.Callback, "", nil, m.Config)
		if err != nil {
			t.Fatal(err)
		}
		result := receiveResult(t, pending)
		if result.Err != nil || result.Manifest == nil {
			t.Fatalf("alias owner unload failed to stage: %+v", result)
		}
		if !reflect.DeepEqual(r.Manifest().CommandCatalog, m.CommandCatalog) {
			t.Fatal("pending unload changed accepted alias claims")
		}
		proposed, ok := result.Manifest.LookupCommand("Probe")
		want := canonical.Binding
		want.LookupName = "Probe"
		if !ok || proposed.Binding != want {
			t.Fatal("unload did not propose the original alias callback and lease")
		}
		if err := r.Acknowledge(result.Revision, accepted); err != nil {
			t.Fatal(err)
		}
		current := r.Manifest()
		entry, _ := current.LookupCommand("Probe")
		message := "claimant"
		if accepted {
			message = "original"
			if entry.Binding != want {
				t.Fatal("accepted unload did not restore the original alias identity")
			}
			force, bang, err := current.ResolveCommand("q!")
			if err != nil || bang || force.Binding.Kind != "native" || force.Binding.Name != "q!" {
				t.Fatal("restored native literal lost precedence over the bang-enabled q alias")
			}
		} else if !reflect.DeepEqual(entry, claimant) {
			t.Fatal("rejected unload retired the claimant's accepted alias")
		}
		pending, err = r.SubmitCommand(CommandCall{Binding: entry.Binding, TypedName: "Probe", Origin: "action", SourceOrigin: "action"}, nil, current.Config, "")
		if err != nil {
			t.Fatal(err)
		}
		result = receiveResult(t, pending)
		if result.Err != nil || len(result.Effects) != 1 || result.Effects[0].Argument != message {
			t.Fatalf("publication selected the wrong alias callback: %+v", result)
		}
	}
}
