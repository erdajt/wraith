package plugin

import (
	"reflect"
	"slices"
	"testing"
)

// TestOwnedCommandClonesAliasStorage detaches caller, visible and hidden layer slices before rollback.
func TestOwnedCommandClonesAliasStorage(t *testing.T) {
	e := moduleProviderFixture(t)
	e.L.SetContext(t.Context())
	if err := e.L.DoString(`
wraith.commands.create("probe", function() end)
package.preload.overlay = function()
	return {
		setup = function()
			wraith.commands.create("probe", function() end, "overlay", { replace = true })
		end,
	}
end
`); err != nil {
		t.Fatal(err)
	}
	base := e.manifest.Commands[0]
	base.Aliases = []string{"Probe", "Probe.inspect"}
	e.setOwnedCommand(base)
	base.Aliases[0] = "Changed"
	if e.commandLayers["probe"][0].command.Aliases[0] != "Probe" || e.manifest.Commands[0].Aliases[0] != "Probe" {
		t.Fatal("owned command retained caller alias storage")
	}
	e.manifest.Commands[0].Aliases[1] = "Changed.visible"
	if e.commandLayers["probe"][0].command.Aliases[1] != "Probe.inspect" {
		t.Fatal("visible metadata shares aliases with its owned layer")
	}
	e.refreshOwnedCommand("probe")
	if err := e.L.DoString(`
wraith.plugins.load("overlay")
`); err != nil {
		t.Fatal(err)
	}
	if len(e.commandLayers["probe"]) != 2 {
		t.Fatal("fixture did not retain the hidden command")
	}
	snapshot := e.cloneOwnership()
	snapshot.commandLayers["probe"][0].command.Aliases[0] = "Changed.snapshot"
	if e.commandLayers["probe"][0].command.Aliases[0] != "Probe" {
		t.Fatal("ownership snapshot shares hidden aliases with live layers")
	}
	snapshot = e.cloneOwnership()
	e.commandLayers["probe"][0].command.Aliases[1] = "Changed.live"
	if snapshot.commandLayers["probe"][0].command.Aliases[1] != "Probe.inspect" {
		t.Fatal("live layer mutation changed the saved ownership snapshot")
	}
	e.ownershipLayers = snapshot
	if err := e.unloadPlugin("overlay"); err != nil {
		t.Fatal(err)
	}
	if len(e.manifest.Commands) != 1 || !slices.Equal(e.manifest.Commands[0].Aliases, []string{"Probe", "Probe.inspect"}) || e.manifest.Commands[0].Callback != base.Callback {
		t.Fatal("restoration lost hidden aliases or callback identity")
	}
}

// TestManifestClonesCommandAliasesAndCatalog detaches nested command metadata and scalar lookup entries.
func TestManifestClonesCommandAliasesAndCatalog(t *testing.T) {
	command := Command{Name: "probe", Callback: "callback", Owner: "owner", Lease: "lease", Aliases: []string{"Probe"}}
	binding := command.Binding()
	if binding.Name != "probe" || binding.LookupName != "probe" {
		t.Fatal("canonical binding does not retain its exact lookup token")
	}
	entry := CommandEntry{Binding: binding, Description: "probe", Bang: true}
	entry.Binding.LookupName = "Probe"
	original := Manifest{Commands: []Command{command}, CommandCatalog: []CommandEntry{entry}}
	copy := cloneManifest(original)
	if !reflect.DeepEqual(copy.Commands, original.Commands) || !reflect.DeepEqual(copy.CommandCatalog, original.CommandCatalog) {
		t.Fatal("manifest clone changed command metadata")
	}
	copy.Commands[0].Aliases[0] = "Changed"
	copy.CommandCatalog[0].Binding.LookupName = "Changed"
	if original.Commands[0].Aliases[0] != "Probe" || original.CommandCatalog[0].Binding.LookupName != "Probe" {
		t.Fatal("manifest clone shares command metadata")
	}
}
