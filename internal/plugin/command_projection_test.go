package plugin

import (
	"reflect"
	"slices"
	"testing"

	"github.com/erdajt/wraith/internal/config"
)

// commandProjectionFixture loads native and generic host actions through the real registry.
func commandProjectionFixture(t *testing.T) *engine {
	t.Helper()
	e, err := load(t.Context(), t.TempDir(), config.Default(), []string{"command.q", "command.?", "command.Bad", "prompt.send"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(e.L.Close)
	t.Cleanup(e.services.close)
	t.Cleanup(e.surfaces.close)
	t.Cleanup(e.invocations.close)
	e.L.SetContext(t.Context())
	return e
}

// attachCommandAliases adds dormant aliases immediately after a real registration without changing its owner.
func attachCommandAliases(t *testing.T, e *engine, name string, aliases ...string) {
	t.Helper()
	index := slices.IndexFunc(e.manifest.Commands, func(command Command) bool { return command.Name == name })
	if index < 0 {
		t.Fatalf("missing fixture command %q", name)
	}
	command := e.manifest.Commands[index]
	command.Aliases = aliases
	owner := e.owner
	e.owner = command.Owner
	defer func() { e.owner = owner }()
	if err := e.validateCommandRegistration(command, true); err != nil {
		t.Fatal(err)
	}
	e.setOwnedCommand(command)
}

// TestOwnedCommandProjectionUsesRegistrationOrder selects the latest eligible owner independently of key sorting.
func TestOwnedCommandProjectionUsesRegistrationOrder(t *testing.T) {
	e := commandProjectionFixture(t)
	if err := e.L.DoString(`
package.preload.first = function()
	return {
		setup = function()
			wraith.commands.create("zulu", function() end, "first command", { bang = true, arguments = true })
		end,
	}
end
package.preload.second = function()
	return {
		setup = function()
			wraith.commands.create("alpha", function() end)
		end,
	}
end
wraith.plugins.load("first")
`); err != nil {
		t.Fatal(err)
	}
	attachCommandAliases(t, e, "zulu", "Shared", "q")
	first, _ := e.manifest.LookupCommand("Shared")
	firstOrder := e.commandLayers["zulu"][0].order
	canonical, _ := e.manifest.LookupCommand("zulu")
	expected := canonical
	expected.Binding.LookupName = "Shared"
	if !reflect.DeepEqual(first, expected) || !first.Bang || !first.NeedsArgument || first.Description != "first command" {
		t.Fatal("alias projection changed canonical identity or metadata")
	}
	if err := e.L.DoString(`wraith.plugins.load("second")`); err != nil {
		t.Fatal(err)
	}
	attachCommandAliases(t, e, "alpha", "Shared", "q")
	second, _ := e.manifest.LookupCommand("Shared")
	if first.Binding.Name != "zulu" || second.Binding.Name != "alpha" || e.commandLayers["alpha"][0].order <= firstOrder {
		t.Fatal("catalog did not follow real registration order")
	}

	before := slices.Clone(e.manifest.CommandCatalog)
	for range 20 {
		e.rebuildCommandCatalog()
		if !reflect.DeepEqual(e.manifest.CommandCatalog, before) {
			t.Fatal("map iteration changed the command projection")
		}
	}
	if err := e.unloadPlugin("second"); err != nil {
		t.Fatal(err)
	}
	restored, ok := e.manifest.LookupCommand("Shared")
	if !ok || !reflect.DeepEqual(restored, first) {
		t.Fatal("unloading latest claimant did not restore earlier alias")
	}
	if err := e.unloadPlugin("first"); err != nil {
		t.Fatal(err)
	}
	if _, ok := e.manifest.LookupCommand("Shared"); ok || e.actions["command.Shared"] {
		t.Fatal("removed alias remained in the catalog or action map")
	}
	native, ok := e.manifest.LookupCommand("q")
	if !ok || native.Binding != (CommandBinding{Kind: "native", Name: "q", LookupName: "q"}) || !e.actions["command.q"] {
		t.Fatal("last alias removal did not restore native fallback")
	}
}

// TestCommandProjectionPreservesGenericHostActions filters typed entries without deleting valid generic dispatch.
func TestCommandProjectionPreservesGenericHostActions(t *testing.T) {
	e := commandProjectionFixture(t)
	for _, token := range []string{"q", "?"} {
		if entry, ok := e.manifest.LookupCommand(token); !ok || entry.Binding.Kind != "native" {
			t.Fatalf("native token %q missing at initialization", token)
		}
	}
	if _, ok := e.manifest.LookupCommand("Bad"); ok {
		t.Fatal("invalid command spelling entered the typed catalog")
	}
	if err := e.L.DoString(`wraith.commands.create("probe", function() end)`); err != nil {
		t.Fatal(err)
	}
	attachCommandAliases(t, e, "probe", "Probe")
	if err := e.L.DoString(`assert(wraith.commands.release("probe"))`); err != nil {
		t.Fatal(err)
	}
	if e.actions["command.Probe"] || e.actions["command.probe"] || !e.actions["command.Bad"] || !e.actions["prompt.send"] {
		t.Fatal("catalog rebuild retained plugin aliases or removed generic host actions")
	}

	if err := e.L.DoString(`
wraith.action("command.Bad", "generic")
wraith.action("prompt.send", "prompt")
`); err != nil {
		t.Fatal(err)
	}
	if len(e.effects) != 2 || e.effects[0].Name != "command.Bad" || e.effects[0].Argument != "generic" || e.effects[1].Name != "prompt.send" {
		t.Fatal("typed catalog filtering changed existing generic action dispatch")
	}
}

// TestCommandProjectionReplacesSameOwnerAliases removes old claims without retaining a restorable layer.
func TestCommandProjectionReplacesSameOwnerAliases(t *testing.T) {
	e := commandProjectionFixture(t)
	if err := e.L.DoString(`wraith.commands.create("probe", function() end)`); err != nil {
		t.Fatal(err)
	}
	attachCommandAliases(t, e, "probe", "Old", "q")
	original, _ := e.manifest.LookupCommand("Old")
	if err := e.L.DoString(`wraith.commands.create("probe", function() end, "replacement", { replace = true })`); err != nil {
		t.Fatal(err)
	}
	attachCommandAliases(t, e, "probe", "New")
	if len(e.commandLayers["probe"]) != 1 {
		t.Fatal("same-owner replacement retained a restorable prior definition")
	}
	if _, ok := e.manifest.LookupCommand("Old"); ok || e.actions["command.Old"] {
		t.Fatal("same-owner replacement retained an old alias claim")
	}
	replacement, ok := e.manifest.LookupCommand("New")
	if !ok || replacement.Binding.Callback == original.Binding.Callback || replacement.Binding.Owner != original.Binding.Owner || replacement.Description != "replacement" {
		t.Fatal("replacement alias did not bind the new same-owner definition")
	}
	if native, ok := e.manifest.LookupCommand("q"); !ok || native.Binding.Kind != "native" {
		t.Fatal("same-owner alias removal failed to restore native fallback")
	}
}
