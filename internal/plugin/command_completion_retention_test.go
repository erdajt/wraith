package plugin

import (
	"fmt"
	"slices"
	"testing"
)

// TestCompletionHiddenOwnersRestorePrivateFunctions retains lower completers without exposing them as commands.
func TestCompletionHiddenOwnersRestorePrivateFunctions(t *testing.T) {
	for _, tombstone := range []bool{false, true} {
		t.Run(fmt.Sprint(tombstone), func(t *testing.T) {
			e := commandAdmissionFixture(t)
			installCompletionRegistration(e)
			if err := e.L.DoString(`
package.preload.lower = function()
	return {
		setup = function()
			register_pair("probe", function() end, function()
				return "lower"
			end)
		end,
	}
end
package.preload.upper = function()
	return {
		setup = function()
			if tombstone then
				wraith.commands.delete("probe")
			else
				register_pair("probe", function() end, function()
					return "upper"
				end, true)
			end
		end,
	}
end
wraith.plugins.load("lower")
`); err != nil {
				t.Fatal(err)
			}
			original := e.manifest.Commands[0]
			original.Aliases = []string{"Probe", "q"}
			owner := e.owner
			e.owner = original.Owner
			e.setOwnedCommand(original)
			e.owner = owner
			e.acceptExtensions()
			if err := e.L.DoString(fmt.Sprintf("tombstone = %t\nwraith.plugins.load(\"upper\")", tombstone)); err != nil {
				t.Fatal(err)
			}
			e.acceptExtensions()
			e.pruneCallbacks()
			if e.functions[original.Complete] == nil || slices.Contains(e.manifest.Callbacks, original.Complete) || e.functions[original.Callback] == nil {
				t.Fatal("covering owner lost or exposed the hidden private function")
			}
			if entry, ok := e.manifest.LookupCommand("q"); !ok || entry.Binding.Kind != "native" || entry.Complete != "" {
				t.Fatal("hidden command completer contaminated native fallback")
			}

			if err := e.unloadPlugin("upper"); err != nil {
				t.Fatal(err)
			}
			e.acceptExtensions()
			e.pruneCallbacks()
			for _, name := range []string{"probe", "Probe", "q"} {
				entry, ok := e.manifest.LookupCommand(name)
				if !ok || entry.Complete != original.Complete || entry.Binding.Callback != original.Callback {
					t.Fatalf("owner removal failed to restore the original pair: %+v", entry)
				}
			}

			if err := e.unloadPlugin("lower"); err != nil {
				t.Fatal(err)
			}
			e.acceptExtensions()
			e.pruneCallbacks()
			if e.functions[original.Complete] != nil || e.functions[original.Callback] != nil {
				t.Fatal("final owner removal retained unreachable functions")
			}
		})
	}
}

// TestCompletionFailedSetupRestoresPair rolls back private registrations through a real package savepoint.
func TestCompletionFailedSetupRestoresPair(t *testing.T) {
	e := commandAdmissionFixture(t)
	installCompletionRegistration(e)
	if err := e.L.DoString(`
register_pair("probe", function() end, function()
	return "original"
end)
package.preload.broken = function()
	return {
		setup = function()
			register_pair("probe", function() end, function()
				return "failed"
			end, true)
			error("setup failed")
		end,
	}
end
`); err != nil {
		t.Fatal(err)
	}
	before := e.captureRegistry()
	if err := e.L.DoString(`
assert(not pcall(wraith.plugins.load, "broken"))
`); err != nil {
		t.Fatal(err)
	}
	e.pruneCallbacks()
	current := e.manifest.Commands[0]
	if current.Complete != before.manifest.Commands[0].Complete || current.Callback != before.manifest.Commands[0].Callback || len(e.functions) != len(before.functions) || e.functions[current.Complete] == nil || slices.Contains(e.manifest.Callbacks, current.Complete) {
		t.Fatal("failed runtime setup changed the original pair or leaked private callbacks")
	}
	if len(e.packages) != len(before.packages) || !e.surfaces.OwnerValid(current.Owner, current.Lease) {
		t.Fatal("failed setup changed original owner validity or retained the broken package")
	}
}
