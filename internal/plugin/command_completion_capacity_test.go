package plugin

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"testing"

	lua "github.com/yuin/gopher-lua"
)

// TestCompletionPairCapacityIsAtomic reserves both callbacks before mutating owner receipts or definitions.
func TestCompletionPairCapacityIsAtomic(t *testing.T) {
	for _, available := range []int{0, 1, 2} {
		t.Run(fmt.Sprint(available), func(t *testing.T) {
			e := commandAdmissionFixture(t)
			installCompletionRegistration(e)
			e.L.SetGlobal("listener_count", lua.LNumber(512-available))
			if err := e.L.DoString(`
package.preload.candidate = function()
	return { setup = function() end }
end
wraith.plugins.load("candidate")
for index = 1, listener_count do
	wraith.events.on("test.capacity" .. math.floor((index - 1) / 32), function() end)
end
`); err != nil {
				t.Fatal(err)
			}
			e.owner = e.packages["candidate"].owner
			if e.owner == "" || e.surfaceOwners[e.owner] != "" || len(e.functions) != 512-available {
				t.Fatal("capacity fixture did not use a live, lease-free owner and retained listeners")
			}
			functions, owners := maps.Clone(e.functions), maps.Clone(e.surfaceOwners)
			layers, serial := e.cloneOwnership(), e.serial
			err := e.L.DoString(`
register_pair("probe", function() end, function()
	return {}
end)
`)
			if available < 2 {
				if err == nil || !reflect.DeepEqual(functions, e.functions) || !reflect.DeepEqual(owners, e.surfaceOwners) || !reflect.DeepEqual(layers, e.cloneOwnership()) || serial != e.serial {
					t.Fatal("refused pair changed retained callbacks, serial, ownership or layers")
				}
				if available == 0 {
					if err := e.L.DoString(`
assert(not pcall(wraith.commands.create, "ordinary", function() end))
`); err != nil {
						t.Fatal(err)
					}
					if e.serial != serial || !reflect.DeepEqual(owners, e.surfaceOwners) || !reflect.DeepEqual(functions, e.functions) {
						t.Fatal("ordinary capacity refusal allocated a callback or owner lease")
					}
				}
				return
			}
			if err != nil || len(e.functions) != 512 || e.serial != serial+2 {
				t.Fatalf("exact two-slot pair failed: %v", err)
			}
			command := e.manifest.Commands[0]
			if command.Owner != e.owner || command.Callback == command.Complete || e.functions[command.Complete] == nil || slices.Contains(e.manifest.Callbacks, command.Complete) {
				t.Fatal("full-capacity pair lost private identity or ownership")
			}
		})
	}
}

// TestCompletionReplacementCapacityPreservesOldPair keeps retained old generations during caught refusal.
func TestCompletionReplacementCapacityPreservesOldPair(t *testing.T) {
	e := commandAdmissionFixture(t)
	installCompletionRegistration(e)
	if err := e.L.DoString(`
register_pair("probe", function() end, function()
	return "old"
end)
listeners = {}
for index = 1, 509 do
	listeners[index] = wraith.events.on("test.capacity" .. math.floor((index - 1) / 32), function() end)
end
`); err != nil {
		t.Fatal(err)
	}
	e.acceptExtensions()
	before, serial := e.captureRegistry(), e.serial
	if err := e.L.DoString(`
assert(not pcall(register_pair, "probe", function() end, function()
	return "new"
end, true))
`); err != nil {
		t.Fatal(err)
	}
	if e.serial != serial || !reflect.DeepEqual(before.functions, e.functions) || !reflect.DeepEqual(before.ownershipLayers, e.cloneOwnership()) || !reflect.DeepEqual(before.manifest.CommandCatalog, e.manifest.CommandCatalog) {
		t.Fatal("caught replacement refusal partially changed the existing pair")
	}

	if err := e.L.DoString(`
wraith.events.off(listeners[1])
register_pair("probe", function() end, function()
	return "new"
end, true)
`); err != nil {
		t.Fatal(err)
	}
	current := e.manifest.Commands[0]
	old := before.manifest.Commands[0]
	if current.Complete == old.Complete || len(e.functions) != 512 || e.functions[old.Complete] == nil || slices.Contains(e.manifest.Callbacks, current.Complete) {
		t.Fatal("reclaimed listener did not allow replacement while retaining accepted old completion")
	}
	e.acceptExtensions()
	e.pruneCallbacks()
	if e.functions[old.Complete] != nil || e.functions[current.Complete] == nil {
		t.Fatal("acceptance did not release the superseded private callback")
	}
}
