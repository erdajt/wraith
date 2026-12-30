package plugin

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// TestAliasEffectsRejectClaimChange checks the final alias owner independently of canonical visibility.
func TestAliasEffectsRejectClaimChange(t *testing.T) {
	e := commandProjectionFixture(t)
	if err := e.L.DoString(`wraith.commands.create("first", function() end)`); err != nil {
		t.Fatal(err)
	}
	attachCommandAliases(t, e, "first", "Shared")
	if err := e.L.DoString(`
package.preload.claimant = function()
	return {
		setup = function()
			wraith.commands.create("second", function() end)
		end,
	}
end
wraith.plugins.load("claimant")
`); err != nil {
		t.Fatal(err)
	}
	attachCommandAliases(t, e, "second", "Shared")
	if err := e.L.DoString(`
package.preload.cover = function()
	return {
		setup = function()
			wraith.commands.create("second", function() end, "cover", { replace = true })
		end,
	}
end
wraith.plugins.load("cover")
wraith.commands.create("change", function()
	wraith.commands.run("Shared")
	wraith.plugins.unload("cover")
end)
`); err != nil {
		t.Fatal(err)
	}
	original, _ := e.manifest.LookupCommand("Shared")
	if original.Binding.Name != "first" {
		t.Fatal("fixture did not expose first claimant under cover")
	}
	catalog, ownership := slices.Clone(e.manifest.CommandCatalog), e.cloneOwnership()
	change, _ := e.manifest.LookupCommand("change")
	result := e.invoke(t.Context(), request{callback: change.Binding.Callback, data: []byte(`{}`), config: e.manifest.Config})
	if result.Err == nil || !strings.Contains(result.Err.Error(), "command destination changed") || result.Manifest != nil || len(result.Effects) != 0 {
		t.Fatalf("alias-only claim theft escaped final staged validation: %+v", result)
	}
	if !reflect.DeepEqual(e.manifest.CommandCatalog, catalog) || !reflect.DeepEqual(e.cloneOwnership(), ownership) {
		t.Fatal("rejected effect batch did not restore original alias claims")
	}
	if err := e.unloadPlugin("cover"); err != nil {
		t.Fatal(err)
	}
	first, _ := e.manifest.LookupCommand("first")
	current, _ := e.manifest.LookupCommand("Shared")
	if first.Binding.Callback != original.Binding.Callback || current.Binding.Name != "second" {
		t.Fatal("fixture did not isolate alias theft from canonical callback retirement")
	}
}

// TestAliasEffectsPermitUnrelatedClaimChanges preserves calls whose exact spelling and destination remain current.
func TestAliasEffectsPermitUnrelatedClaimChanges(t *testing.T) {
	e := commandProjectionFixture(t)
	if err := e.L.DoString(`wraith.commands.create("probe", function() end)`); err != nil {
		t.Fatal(err)
	}
	attachCommandAliases(t, e, "probe", "Probe")
	if err := e.L.DoString(`
package.preload.unrelated = function()
	return {
		setup = function()
			wraith.commands.create("other", function() end)
		end,
	}
end
wraith.plugins.load("unrelated")
`); err != nil {
		t.Fatal(err)
	}
	attachCommandAliases(t, e, "other", "Other")
	if err := e.L.DoString(`
wraith.commands.create("change", function()
	wraith.commands.run("Probe")
	wraith.plugins.unload("unrelated")
end)
`); err != nil {
		t.Fatal(err)
	}
	probe, _ := e.manifest.LookupCommand("Probe")
	change, _ := e.manifest.LookupCommand("change")
	result := e.invoke(t.Context(), request{callback: change.Binding.Callback, data: []byte(`{}`), config: e.manifest.Config})
	if result.Err != nil || result.Manifest == nil || len(result.Effects) != 1 {
		t.Fatalf("unrelated alias removal invalidated frozen call: %+v", result)
	}
	call, ok := result.Effects[0].Data.(CommandCall)
	if !ok || call.Binding != probe.Binding {
		t.Fatal("unrelated publication rerouted the pending alias")
	}
}

// TestAliasEffectsRejectRetiredDestinations rolls back alias runs when the canonical destination changes in the same
// callback.
func TestAliasEffectsRejectRetiredDestinations(t *testing.T) {
	for _, operation := range []string{"replace", "delete", "release", "unload"} {
		t.Run(operation, func(t *testing.T) {
			e := commandProjectionFixture(t)
			if err := e.L.DoString(fmt.Sprintf(`
package.preload.destination = function()
	return {
		setup = function()
			wraith.commands.create("probe", function() end)
		end,
		change = function()
			local operation = %q
			if operation == "replace" then
				wraith.commands.create("probe", function() end, "", { replace = true })
			elseif operation == "delete" then
				wraith.commands.delete("probe")
			else
				assert(wraith.commands.release("probe"))
			end
		end,
	}
end
wraith.plugins.load("destination")
`, operation)); err != nil {
				t.Fatal(err)
			}
			attachCommandAliases(t, e, "probe", "Probe")
			if err := e.L.DoString(fmt.Sprintf(`
wraith.commands.create("change", function()
	wraith.commands.run("Probe")
	if %q == "unload" then
		wraith.plugins.unload("destination")
	else
		wraith.plugins.call("destination", "change")
	end
end)
`, operation)); err != nil {
				t.Fatal(err)
			}
			original, _ := e.manifest.LookupCommand("Probe")
			change, _ := e.manifest.LookupCommand("change")
			result := e.invoke(t.Context(), request{callback: change.Binding.Callback, data: []byte(`{}`), config: e.manifest.Config})
			if result.Err == nil || !strings.Contains(result.Err.Error(), "command destination changed") || result.Manifest != nil || len(result.Effects) != 0 {
				t.Fatalf("retired alias destination escaped publication: %+v", result)
			}
			if restored, ok := e.manifest.LookupCommand("Probe"); !ok || !reflect.DeepEqual(restored, original) {
				t.Fatal("rejected command batch lost the original alias destination")
			}
		})
	}
}
