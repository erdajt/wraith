package plugin

import (
	"fmt"
	"maps"
	"reflect"
	"testing"

	lua "github.com/yuin/gopher-lua"
)

// TestCommandCapacityReservesDeletedCanonicalKeys prevents owner removal from restoring an overflowing registry.
func TestCommandCapacityReservesDeletedCanonicalKeys(t *testing.T) {
	e := commandAdmissionFixture(t)
	if err := e.L.DoString(`
for index = 1, 128 do
	wraith.commands.create("command-" .. index, function()
		wraith.notify("kept")
	end)
end
package.preload.hider = function()
	return {
		setup = function()
			wraith.commands.delete("command-1")
		end,
	}
end
wraith.plugins.load("hider")
`); err != nil {
		t.Fatal(err)
	}
	if len(e.manifest.Commands) != 127 || len(e.commandLayers) != 128 {
		t.Fatal("fixture did not hide a retained canonical key")
	}

	before, serial, callbacks := e.cloneOwnership(), e.serial, len(e.functions)
	leases := maps.Clone(e.surfaceOwners)
	if err := e.L.DoString(`
for _ = 1, 20 do
	local ok, err = pcall(wraith.commands.create, "overflow", function() end)
	assert(not ok and type(err) == "string")
end
`); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(e.cloneOwnership(), before) || e.serial != serial || len(e.functions) != callbacks || !reflect.DeepEqual(e.surfaceOwners, leases) {
		t.Fatal("capacity refusal allocated state or changed retained keys")
	}
	if err := e.L.DoString(`
wraith.plugins.unload("hider")
assert(wraith.commands.release("command-1"))
wraith.commands.create("replacement", function()
	wraith.notify("replacement")
end)
`); err != nil {
		t.Fatal(err)
	}

	e.refreshManifest()
	if len(e.manifest.Commands) != 128 || len(e.commandLayers) != 128 || len(e.functions) != 128 {
		t.Fatal("release failed to reclaim a canonical slot or retained a removed callback")
	}

	command := e.manifest.Commands[len(e.manifest.Commands)-1]
	if command.Name != "replacement" {
		t.Fatal("new command did not occupy the reclaimed slot")
	}
	if err := e.L.CallByParam(lua.P{Fn: e.functions[command.Callback], NRet: 0, Protect: true}); err != nil {
		t.Fatal(err)
	}
	if len(e.effects) != 1 || e.effects[0].Argument != "replacement" {
		t.Fatal("capacity refusal damaged subsequent command execution")
	}
}

// TestCommandAliasCapacityCountsRetainedUnion reclaims only unreferenced names at the native-inclusive bound.
func TestCommandAliasCapacityCountsRetainedUnion(t *testing.T) {
	for _, hidden := range []bool{false, true} {
		t.Run(fmt.Sprint(hidden), func(t *testing.T) {
			e := commandAdmissionFixture(t)
			if err := e.L.DoString(`
for index = 1, 64 do
	wraith.commands.create("command-" .. index, function() end)
end
package.preload.cover = function()
	return {
		setup = function()
			wraith.commands.create("command-64", function() end, "cover", { replace = true })
		end,
	}
end
`); err != nil {
				t.Fatal(err)
			}
			reserved := map[string]bool{}
			for action := range e.builtins {
				for _, entry := range NativeCommandCatalog([]string{action}) {
					reserved[entry.Binding.LookupName] = true
				}
			}
			commands := append([]Command(nil), e.manifest.Commands...)
			for _, command := range commands {
				reserved[command.Name] = true
			}
			for index, command := range commands {
				for alias := 0; alias < 7 && len(reserved) < 512; alias++ {
					name := fmt.Sprintf("Alias%d-%d", index, alias)
					command.Aliases = append(command.Aliases, name)
					reserved[name] = true
				}
				e.setOwnedCommand(command)
			}
			if len(reserved) != 512 {
				t.Fatal("fixture did not reach the native-inclusive token boundary")
			}
			original := e.commandLayers["command-64"][0].command
			if len(original.Aliases) == 0 || len(original.Aliases) >= 8 {
				t.Fatal("fixture cannot distinguish token capacity from per-command alias capacity")
			}
			if hidden {
				if err := e.L.DoString(`
wraith.plugins.load("cover")
`); err != nil {
					t.Fatal(err)
				}
				e.owner = e.packages["cover"].owner
			}
			candidate := Command{Name: "command-64", Aliases: append([]string(nil), original.Aliases...)}
			if !hidden {
				e.builtins["prompt.send"] = true
				e.builtins["command."] = true
				e.builtins["command.Bad"] = true
				e.builtins["command.disabled"] = false
				if err := e.validateCommandRegistration(candidate, true); err != nil {
					t.Fatalf("invalid or disabled native actions consumed token capacity: %v", err)
				}
				e.builtins["command.?"] = true
				if err := e.validateCommandRegistration(candidate, true); err == nil {
					t.Fatal("native help token did not reserve capacity")
				}
				e.builtins["command.?"] = false
			}

			before, serial, callbacks := e.cloneOwnership(), e.serial, len(e.functions)
			leases := maps.Clone(e.surfaceOwners)
			if err := e.validateCommandRegistration(candidate, true); err != nil {
				t.Fatalf("duplicate reservations consumed extra capacity: %v", err)
			}
			candidate.Aliases = append(candidate.Aliases, "OneMore")
			if err := e.validateCommandRegistration(candidate, true); err == nil {
				t.Fatal("513th retained token was admitted")
			}
			candidate.Aliases = candidate.Aliases[:len(candidate.Aliases)-1]
			candidate.Aliases[0] = "ReplacementAlias"
			err := e.validateCommandRegistration(candidate, true)
			if (err == nil) == hidden {
				t.Fatalf("same-owner reclamation ignored hidden reservations: hidden=%t error=%v", hidden, err)
			}
			if !reflect.DeepEqual(e.cloneOwnership(), before) || e.serial != serial || len(e.functions) != callbacks || !reflect.DeepEqual(e.surfaceOwners, leases) {
				t.Fatal("capacity proposal mutated owned state")
			}
		})
	}
}
