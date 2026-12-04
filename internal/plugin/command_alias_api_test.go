package plugin

import (
	"maps"
	"reflect"
	"slices"
	"testing"
)

// TestAliasMetadataDetachesDeclaredAndVisibleNames separates declarations from currently owned spellings.
func TestAliasMetadataDetachesDeclaredAndVisibleNames(t *testing.T) {
	e := commandProjectionFixture(t)
	if err := e.L.DoString(`
wraith.commands.create("probe", function() end, "probe command", { bang = true, arguments = true })
`); err != nil {
		t.Fatal(err)
	}
	attachCommandAliases(t, e, "probe", "Probe", "Shared", "Probe!")
	if err := e.L.DoString(`wraith.commands.create("other", function() end)`); err != nil {
		t.Fatal(err)
	}
	attachCommandAliases(t, e, "other", "Shared")
	catalog := slices.Clone(e.manifest.CommandCatalog)
	before, serial, owners := e.cloneOwnership(), e.serial, maps.Clone(e.surfaceOwners)
	if err := e.L.DoString(`
local canonical = wraith.commands.get("probe")
local alias = wraith.commands.get("Probe")
assert(alias.name == "probe" and alias.definition == canonical.definition)
assert(alias.owner == canonical.owner and alias.lease == canonical.lease)
assert(alias.description == "probe command" and alias.arguments and alias.bang)
assert(table.concat(alias.aliases, ",") == "Probe,Shared,Probe!")
assert(table.concat(alias.visible_aliases, ",") == "Probe,Probe!")
assert(wraith.commands.get("Shared").name == "other")
assert(wraith.commands.get("PROBE") == nil)
alias.aliases[1], alias.visible_aliases[1], alias.name = "mutated", "mutated", "mutated"
local again = wraith.commands.get("Probe")
assert(again.aliases[1] == "Probe" and again.visible_aliases[1] == "Probe" and again.name == "probe")
local native = wraith.commands.get("?")
assert(native.name == "?" and native.kind == "native" and native.definition == "native:?")
assert(native.owner == nil and native.arguments == nil and native.aliases == nil and native.visible_aliases == nil)
`); err != nil {
		t.Fatal(err)
	}
	e.rebuildCommandCatalog()
	if !reflect.DeepEqual(e.manifest.CommandCatalog, catalog) || !reflect.DeepEqual(e.cloneOwnership(), before) || e.serial != serial || !maps.Equal(e.surfaceOwners, owners) || len(e.effects) != 0 {
		t.Fatal("metadata inspection mutated owned definitions or acquired resources")
	}
}

// TestAliasRunFreezesExactLookup keeps programmatic bang separate from literal command spelling.
func TestAliasRunFreezesExactLookup(t *testing.T) {
	e := commandProjectionFixture(t)
	if err := e.L.DoString(`wraith.commands.create("probe", function() end, "", { bang = true })`); err != nil {
		t.Fatal(err)
	}
	attachCommandAliases(t, e, "probe", "Probe", "Literal!")
	if err := e.L.DoString(`
assert(wraith.commands.get("Probe!") == nil)
assert(not pcall(wraith.commands.run, "Probe!"))
assert(not pcall(wraith.commands.run, "Literal!", { bang = true }))
wraith.commands.run("Probe", { argument = " \t'opaque\nλ  ", bang = true })
wraith.commands.run("Literal!")
wraith.commands.run("?")
wraith.action("command.Probe", "raw action")
`); err != nil {
		t.Fatal(err)
	}
	if len(e.effects) != 4 {
		t.Fatalf("invalid exact lookups emitted effects: %+v", e.effects)
	}
	for index, token := range []string{"Probe", "Literal!", "?"} {
		entry, _ := e.manifest.LookupCommand(token)
		call, ok := e.effects[index].Data.(CommandCall)
		if !ok || e.effects[index].Name != "command.execute" || call.Binding != entry.Binding || call.TypedName != token || call.Origin != "action" || call.SourceOrigin != "action" || call.Bang != (index == 0) {
			t.Fatalf("exact call lost lookup identity: %+v", e.effects[index])
		}
		if index == 0 && call.Argument != " \t'opaque\nλ  " {
			t.Fatal("alias run rewrote its raw argument")
		}
	}
	if e.effects[3].Name != "command.Probe" || e.effects[3].Argument != "raw action" {
		t.Fatal("alias registration changed generic action effect semantics")
	}
}
