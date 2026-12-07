package plugin

import (
	"slices"
	"testing"
)

// TestAliasBufferMappingsTrackDestinationOwner binds copied mappings to the command owner rather than the mapper.
func TestAliasBufferMappingsTrackDestinationOwner(t *testing.T) {
	e := commandProjectionFixture(t)
	if err := e.L.DoString(`
package.preload.destination = function()
	return {
		setup = function()
			wraith.commands.create("probe", function() end)
		end,
	}
end
wraith.plugins.load("destination")
`); err != nil {
		t.Fatal(err)
	}
	attachCommandAliases(t, e, "probe", "Probe")
	entry, _ := e.manifest.LookupCommand("Probe")
	if err := e.L.DoString(`
local buffer = wraith.buffers.create({ lines = { "shared" } })
wraith.buffers.set_keymap(buffer, "buffer.normal", "x", "command.Probe")
wraith.buffers.set_keymap(buffer, "buffer.normal", "y", "command.Probe")
wraith.buffers.set_keymap(buffer, "buffer.normal", "q", "command.q")
wraith.buffers.set_keymap(buffer, "buffer.normal", "b", "command.Bad")
local revision = wraith.buffers.get(buffer).revision
assert(not pcall(wraith.buffers.set_keymap, buffer, "buffer.normal", "z", "command.Missing"))
assert(wraith.buffers.get(buffer).revision == revision)
`); err != nil {
		t.Fatal(err)
	}
	if len(e.effects) != 5 {
		t.Fatalf("failed mapping emitted a surface mutation: %+v", e.effects)
	}
	id := ""
	for index, effect := range e.effects {
		mutation, ok := effect.Data.(SurfaceMutation)
		if !ok || effect.Name != "surface.apply" {
			t.Fatalf("mapping emitted unexpected effect: %+v", effect)
		}
		if index == 0 {
			id = mutation.ID
		} else if index <= 2 {
			if mutation.TargetOwner != entry.Binding.Owner || mutation.Owner == mutation.TargetOwner {
				t.Fatal("alias mapping did not retain its canonical destination owner")
			}
		} else if mutation.TargetOwner != "" {
			t.Fatal("native or generic host mapping acquired a plugin destination owner")
		}
		if _, err := e.surfaces.Apply(mutation); err != nil {
			t.Fatal(err)
		}
	}
	before, err := e.surfaces.Buffer(id)
	if err != nil || len(before.Keymaps) != 4 {
		t.Fatalf("mapping mutations did not reach the real surface store: %+v, %v", before, err)
	}
	if err := e.unloadPlugin("destination"); err != nil {
		t.Fatal(err)
	}
	preview, err := e.previewSurfaces().Buffer(id)
	if err != nil || len(preview.Keymaps) != 2 || !slices.Contains(e.surfaceReleased, entry.Binding.Owner) {
		t.Fatalf("owner unload did not stage copied alias mapping removal: %+v, %v", preview, err)
	}
	for _, owner := range e.surfaceReleased {
		e.surfaces.RevokeOwner(owner)
	}
	buffer, err := e.surfaces.Buffer(id)
	if err != nil || len(buffer.Keymaps) != 2 {
		t.Fatalf("accepted owner revocation retained copied alias mappings: %+v, %v", buffer, err)
	}
	for _, binding := range buffer.Keymaps {
		if binding.Action != "command.q" && binding.Action != "command.Bad" {
			t.Fatalf("owner revocation retained an alias mapping: %+v", binding)
		}
	}
}
