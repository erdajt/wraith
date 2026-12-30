package plugin

import (
	"fmt"
	"reflect"
	"slices"
	"testing"
)

// TestCompletionPublicationRetainsAcceptedPrivateIdentity protects the accepted baseline while its replacement awaits a
// decision.
func TestCompletionPublicationRetainsAcceptedPrivateIdentity(t *testing.T) {
	for _, accepted := range []bool{false, true} {
		t.Run(fmt.Sprint(accepted), func(t *testing.T) {
			e := commandAdmissionFixture(t)
			installCompletionRegistration(e)
			if err := e.L.DoString(`
register_pair("probe", function()
	wraith.notify("original")
end, function()
	return "original completion"
end)
wraith.commands.create("change", function()
	register_pair("probe", function()
		wraith.notify("replacement")
	end, function()
		return "replacement completion"
	end, true)
end)
`); err != nil {
				t.Fatal(err)
			}
			command := e.manifest.Commands[0]
			command.Aliases = []string{"Probe"}
			e.setOwnedCommand(command)
			e.acceptExtensions()
			original, _ := e.manifest.LookupCommand("probe")
			change, _ := e.manifest.LookupCommand("change")
			r := deferredActor(t, e)
			result := invokeDeferredRequest(t, e, r, change.Binding.Callback, "", nil)
			if result.Err != nil || result.Manifest == nil {
				t.Fatalf("private replacement did not stage: %+v", result)
			}
			candidate, ok := result.Manifest.LookupCommand("probe")
			if !ok || candidate.Complete == original.Complete || candidate.Binding.Callback == original.Binding.Callback || len(e.commandLayers["probe"]) != 1 {
				t.Fatal("same-owner replacement retained or mixed the old pair")
			}
			if e.functions[original.Complete] == nil || e.functions[candidate.Complete] == nil || slices.Contains(result.Manifest.Callbacks, original.Complete) || slices.Contains(result.Manifest.Callbacks, candidate.Complete) {
				t.Fatal("staged pruning lost or exposed accepted private callbacks")
			}
			publishDeferredResult(t, e, r, accepted, func() {
				if entry, ok := r.Manifest().LookupCommand("probe"); !ok || !reflect.DeepEqual(entry, original) {
					t.Fatal("unacknowledged metadata replaced the accepted snapshot")
				}
			})

			want, removed, marker := original, candidate.Complete, "original"
			if accepted {
				want, removed, marker = candidate, original.Complete, "replacement"
			}
			e.pruneCallbacks()
			if entry, ok := r.Manifest().LookupCommand("probe"); !ok || !reflect.DeepEqual(entry, want) || e.functions[want.Complete] == nil || e.functions[removed] != nil || slices.Contains(e.manifest.Callbacks, want.Complete) {
				t.Fatal("publication did not restore or retire the correct private generation")
			}
			alias, found := r.Manifest().LookupCommand("Probe")
			if accepted && found || !accepted && (!found || alias.Complete != original.Complete) {
				t.Fatal("replacement publication selected the wrong alias completion metadata")
			}
			result = invokeDeferredRequest(t, e, r, want.Binding.Callback, "", nil)
			if result.Err != nil || len(result.Effects) != 1 || result.Effects[0].Argument != marker {
				t.Fatalf("accepted execution identity changed: %+v", result)
			}
		})
	}
}

// TestCompletionCallbackFailureRestoresPrivateIdentity rejects paired registrations through the ordinary actor rollback
// path.
func TestCompletionCallbackFailureRestoresPrivateIdentity(t *testing.T) {
	e := commandAdmissionFixture(t)
	installCompletionRegistration(e)
	if err := e.L.DoString(`
register_pair("probe", function() end, function()
	return "original"
end)
wraith.commands.create("change", function()
	register_pair("probe", function() end, function()
		return "failed"
	end, true)
	error("reject replacement")
end)
`); err != nil {
		t.Fatal(err)
	}
	e.acceptExtensions()
	original, _ := e.manifest.LookupCommand("probe")
	change, _ := e.manifest.LookupCommand("change")
	functions := len(e.functions)
	result := invokeDeferredRequest(t, e, deferredActor(t, e), change.Binding.Callback, "", nil)
	if result.Err == nil || result.Manifest != nil {
		t.Fatal("failed callback published private completion metadata")
	}
	e.pruneCallbacks()
	if entry, ok := e.manifest.LookupCommand("probe"); !ok || !reflect.DeepEqual(entry, original) || e.functions[original.Complete] == nil || len(e.functions) != functions || slices.Contains(e.manifest.Callbacks, original.Complete) {
		t.Fatal("failed callback changed the accepted pair or leaked a private function")
	}
}
