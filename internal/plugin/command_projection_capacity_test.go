package plugin

import (
	"fmt"
	"reflect"
	"slices"
	"testing"
)

// TestCommandProjectionRestoresAtCatalogCapacity keeps restored claims bounded and deterministically ordered.
func TestCommandProjectionRestoresAtCatalogCapacity(t *testing.T) {
	e := commandProjectionFixture(t)
	for index := range 64 {
		name := fmt.Sprintf("entry-%02d", index)
		if err := e.L.DoString(fmt.Sprintf(`wraith.commands.create(%q, function() end)`, name)); err != nil {
			t.Fatal(err)
		}
		count := 7
		if index == 63 {
			count = 5
		}
		aliases := make([]string, count)
		for alias := range aliases {
			aliases[alias] = fmt.Sprintf("Alias%02d-%d", index, alias)
		}
		attachCommandAliases(t, e, name, aliases...)
	}
	if len(e.manifest.CommandCatalog) != 512 {
		t.Fatalf("expected 512 native-inclusive visible tokens, got %d", len(e.manifest.CommandCatalog))
	}
	before := slices.Clone(e.manifest.CommandCatalog)
	for index, entry := range before {
		if index > 0 && before[index-1].Binding.LookupName >= entry.Binding.LookupName {
			t.Fatal("catalog tokens are duplicated or unsorted")
		}
		if !e.actions["command."+entry.Binding.LookupName] {
			t.Fatalf("catalog entry %q has no action", entry.Binding.LookupName)
		}
	}

	if err := e.L.DoString(`
package.preload.cover = function()
	return {
		setup = function()
			for index = 0, 63 do
				wraith.commands.delete(string.format("entry-%02d", index))
			end
		end,
	}
end
wraith.plugins.load("cover")
`); err != nil {
		t.Fatal(err)
	}
	if len(e.manifest.CommandCatalog) != 2 || len(e.commandLayers) != 64 {
		t.Fatal("tombstones failed to hide claims while retaining canonical ownership")
	}
	if e.actions["command.Alias00-0"] || e.actions["command.entry-00"] {
		t.Fatal("hidden commands retained generated action keys")
	}
	if err := e.unloadPlugin("cover"); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(e.manifest.CommandCatalog, before) {
		t.Fatal("bulk owner removal changed the bounded catalog or destination identities")
	}
	for _, entry := range before {
		if !e.actions["command."+entry.Binding.LookupName] {
			t.Fatalf("restored entry %q lost its action", entry.Binding.LookupName)
		}
	}
}
