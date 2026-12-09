package plugin

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// TestHiddenCommandAliasesRestoreEligibleClaims excludes covered and deleted definitions from alias competition.
func TestHiddenCommandAliasesRestoreEligibleClaims(t *testing.T) {
	for _, deleted := range []bool{false, true} {
		for _, first := range []string{"claimant", "cover"} {
			t.Run(fmt.Sprintf("deleted=%t/first=%s", deleted, first), func(t *testing.T) {
				e := commandProjectionFixture(t)
				if err := e.L.DoString(`
wraith.commands.create("scan", function() end)
package.preload.claimant = function()
	return {
		setup = function()
			wraith.commands.create("search", function() end)
		end,
	}
end
package.preload.cover = function()
	return {
		setup = function()
			if delete_original then
				wraith.commands.delete("scan")
			else
				wraith.commands.create("scan", function() end, "covered", { replace = true })
			end
		end,
	}
end
`); err != nil {
					t.Fatal(err)
				}
				attachCommandAliases(t, e, "scan", "Scan")
				original, _ := e.manifest.LookupCommand("Scan")
				if err := e.L.DoString(fmt.Sprintf(`
wraith.plugins.load("claimant")
delete_original = %t
`, deleted)); err != nil {
					t.Fatal(err)
				}
				attachCommandAliases(t, e, "search", "Scan")
				claimant, _ := e.manifest.LookupCommand("Scan")
				if err := e.L.DoString(`wraith.plugins.load("cover")`); err != nil {
					t.Fatal(err)
				}
				if got, ok := e.manifest.LookupCommand("Scan"); !ok || !reflect.DeepEqual(got, claimant) {
					t.Fatal("covering one canonical definition displaced another owner's alias")
				}

				if err := e.unloadPlugin(first); err != nil {
					t.Fatal(err)
				}
				got, ok := e.manifest.LookupCommand("Scan")
				if first == "claimant" && (ok || e.actions["command.Scan"]) {
					t.Fatal("hidden alias became eligible before its covering owner left")
				}
				if first == "cover" && (!ok || !reflect.DeepEqual(got, claimant)) {
					t.Fatal("restoration displaced a newer eligible claim")
				}
				last := "claimant"
				if first == last {
					last = "cover"
				}
				if err := e.unloadPlugin(last); err != nil {
					t.Fatal(err)
				}
				if got, ok := e.manifest.LookupCommand("Scan"); !ok || !reflect.DeepEqual(got, original) || !e.actions["command.Scan"] {
					t.Fatal("last owner removal did not restore the original alias identity")
				}
			})
		}
	}
}

// TestCommandProjectionRollsBackFailedCallback restores catalog claims and ownership after a real callback failure.
func TestCommandProjectionRollsBackFailedCallback(t *testing.T) {
	e := commandProjectionFixture(t)
	if err := e.L.DoString(`
package.preload.destination = function()
	return {
		setup = function()
			wraith.commands.create("scan", function() end)
		end,
	}
end
wraith.plugins.load("destination")
`); err != nil {
		t.Fatal(err)
	}
	attachCommandAliases(t, e, "scan", "Scan", "q")
	if err := e.L.DoString(`
wraith.commands.create("change", function()
	wraith.plugins.unload("destination")
	wraith.commands.create("replacement", function() end)
	error("rollback requested")
end)
`); err != nil {
		t.Fatal(err)
	}
	before := slices.Clone(e.manifest.CommandCatalog)
	ownership, actions := e.cloneOwnership(), maps.Clone(e.actions)
	change, _ := e.manifest.LookupCommand("change")
	result := e.invoke(t.Context(), request{callback: change.Binding.Callback, data: []byte(`{}`), config: e.manifest.Config})
	if result.Err == nil || !strings.Contains(result.Err.Error(), "rollback requested") || result.Manifest != nil || len(result.Effects) != 0 {
		t.Fatalf("failed callback published a catalog change: %+v", result)
	}
	if !reflect.DeepEqual(e.manifest.CommandCatalog, before) || !reflect.DeepEqual(e.cloneOwnership(), ownership) || !maps.Equal(e.actions, actions) {
		t.Fatal("callback rollback changed catalog, registration order, or host actions")
	}
	e.rebuildCommandCatalog()
	if !reflect.DeepEqual(e.manifest.CommandCatalog, before) {
		t.Fatal("restored ownership no longer projects to the accepted catalog")
	}
	if err := e.unloadPlugin("destination"); err != nil {
		t.Fatal(err)
	}
	if _, ok := e.manifest.LookupCommand("Scan"); ok {
		t.Fatal("rollback prevented later owner removal")
	}
}
