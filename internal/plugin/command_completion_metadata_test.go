package plugin

import (
	"maps"
	"reflect"
	"slices"
	"testing"

	lua "github.com/yuin/gopher-lua"
)

// installCompletionRegistration exposes the private commit path only inside a test-owned VM.
func installCompletionRegistration(e *engine) {
	e.L.SetGlobal("register_pair", e.L.NewFunction(func(L *lua.LState) int {
		e.registration(L)
		command := Command{Name: L.CheckString(1), Description: "private completion fixture"}
		if err := e.validateCommandRegistration(command, L.OptBool(4, false)); err != nil {
			L.RaiseError("%v", err)
		}
		e.registerCommand(L, command, L.CheckFunction(2), L.CheckFunction(3))
		return 0
	}))
}

// TestCompletionMetadataKeepsExecutionPublic preserves separate private completion and ordinary command identities.
func TestCompletionMetadataKeepsExecutionPublic(t *testing.T) {
	e := commandAdmissionFixture(t)
	installCompletionRegistration(e)
	if err := e.L.DoString(`
register_pair("probe", function()
	wraith.notify("execute")
end, function()
	return "complete"
end)
`); err != nil {
		t.Fatal(err)
	}
	command := e.manifest.Commands[0]
	if command.Callback == "" || command.Complete == "" || command.Callback == command.Complete || !slices.Contains(e.manifest.Callbacks, command.Callback) || slices.Contains(e.manifest.Callbacks, command.Complete) || e.actions[command.Complete] {
		t.Fatal("private commit exposed its completer or lost execution identity")
	}
	if e.callbackOwners[command.Callback] != "config" || e.callbackOwners[command.Complete] != "config" || !e.surfaces.OwnerValid(command.Owner, command.Lease) {
		t.Fatal("paired callbacks do not share legitimate command ownership")
	}
	command.Aliases = []string{"Probe", "q"}
	e.setOwnedCommand(command)
	e.pruneCallbacks()
	for _, lookup := range []string{"probe", "Probe", "q"} {
		entry, ok := e.manifest.LookupCommand(lookup)
		want := command.Binding()
		want.LookupName = lookup
		if !ok || entry.Binding != want || entry.Complete != command.Complete {
			t.Fatalf("projection combined different definition identities: %+v", entry)
		}
	}
	if slices.Contains(e.manifest.Callbacks, command.Complete) || e.functions[command.Complete] == nil {
		t.Fatal("pruning exposed or removed a private completer")
	}
	e.L.SetGlobal("complete_id", lua.LString(command.Complete))
	if err := e.L.DoString(`
assert(not pcall(wraith.action, complete_id))
`); err != nil {
		t.Fatal(err)
	}

	copy := cloneManifest(e.manifest)
	originalEntry := e.manifest.CommandCatalog[0]
	copy.Commands[0].Complete = "changed"
	copy.CommandCatalog[0].Complete = "changed"
	owned := e.cloneOwnership()
	owned.commandLayers["probe"][0].command.Complete = "changed"
	if e.manifest.Commands[0].Complete != command.Complete || e.commandLayers["probe"][0].command.Complete != command.Complete {
		t.Fatal("metadata copies changed live completion identity")
	}
	if entry, ok := e.manifest.LookupCommand(originalEntry.Binding.LookupName); !ok || !reflect.DeepEqual(entry, originalEntry) {
		t.Fatal("catalog copy changed the original projected identity")
	}
	for _, entry := range e.manifest.CommandCatalog {
		if entry.Binding.Kind == "native" && entry.Complete != "" {
			t.Fatal("native fallback acquired a completer")
		}
	}

	r := deferredActor(t, e)
	result := invokeDeferredRequest(t, e, r, command.Callback, "", nil)
	if result.Err != nil || len(result.Effects) != 1 || result.Effects[0].Argument != "execute" {
		t.Fatalf("ordinary execution changed: %+v", result)
	}
}

// TestCompletionOptionRemainsUnavailable keeps dormant metadata from activating an unfinished public API.
func TestCompletionOptionRemainsUnavailable(t *testing.T) {
	e := commandAdmissionFixture(t)
	functions, owners := maps.Clone(e.functions), maps.Clone(e.surfaceOwners)
	layers, serial := e.cloneOwnership(), e.serial
	if err := e.L.DoString(`
assert(not pcall(wraith.commands.create, "probe", function() end, "probe", {
	complete = function()
		return {}
	end,
}))
`); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(functions, e.functions) || e.serial != serial || !reflect.DeepEqual(layers, e.cloneOwnership()) || !reflect.DeepEqual(owners, e.surfaceOwners) {
		t.Fatal("refused public completion changed allocation or ownership")
	}

	if err := e.L.DoString(`
wraith.commands.create("ordinary", function() end)
`); err != nil {
		t.Fatal(err)
	}
	if len(e.functions) != len(functions)+1 || len(e.manifest.Commands) != 1 || e.manifest.Commands[0].Name != "ordinary" || e.manifest.Commands[0].Complete != "" {
		t.Fatal("ordinary registration gained a private completer")
	}
}
