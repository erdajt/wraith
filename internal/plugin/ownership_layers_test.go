package plugin

import (
	"slices"
	"testing"

	"github.com/erdajt/wraith/internal/config"
	"github.com/erdajt/wraith/internal/keymap"
)

func ownershipFixture() *engine {
	e := &engine{manifest: Manifest{Config: config.Default()}, actions: map[string]bool{}, builtins: map[string]bool{}, events: map[string][]string{}}
	e.initOwnership()
	return e
}

func TestOwnerRemovalRestoresCommandsAndSubscriptions(t *testing.T) {
	e := ownershipFixture()
	for _, owner := range []string{"config", "first", "second"} {
		e.owner = owner
		e.setOwnedCommand(Command{Name: "inspect", Callback: owner})
		e.callbackOwners[owner] = owner
		e.events["project.changed"] = append(e.events["project.changed"], owner)
	}
	e.removeOwnerRegistrations("first")
	if e.manifest.Commands[0].Callback != "second" {
		t.Fatal("removing a covered owner changed the active command")
	}
	e.removeOwnerRegistrations("second")
	if e.manifest.Commands[0].Callback != "config" || !slices.Equal(e.events["project.changed"], []string{"config"}) {
		t.Fatalf("configuration was not restored: commands=%v events=%v", e.manifest.Commands, e.events)
	}
	e.removeOwnerRegistrations("config")
	if len(e.manifest.Commands) != 0 || e.actions["command.inspect"] {
		t.Fatal("removed custom command remained callable")
	}

	e.builtins["command.quit"] = true
	e.setOwnedCommand(Command{Name: "quit", Callback: "override"})
	e.removeOwnerRegistrations(e.owner)
	if !e.actions["command.quit"] {
		t.Fatal("removing an override removed the built-in action")
	}
}

func TestOwnerBindingsUseCanonicalKeysAndRetainHiddenCallbacks(t *testing.T) {
	e := ownershipFixture()
	id, err := bindingIdentity(keymap.Binding{Mode: "prompt.normal", Keys: "<C-m>"})
	if err != nil {
		t.Fatal(err)
	}
	alias, err := bindingIdentity(keymap.Binding{Mode: "prompt.normal", Keys: "<enter>"})
	if err != nil || alias != id {
		t.Fatalf("equivalent key identities: %q %q %v", id, alias, err)
	}
	local, err := bindingIdentity(keymap.Binding{Buffer: "owned-buffer", Mode: "prompt.normal", Keys: "<enter>"})
	if err != nil || local == id {
		t.Fatal("buffer-local binding shared a global ownership identity")
	}
	e.setOwnedBinding(id, keymap.Binding{Mode: "prompt.normal", Keys: "<C-m>", Action: "base"}, false)
	e.owner = "extension"
	e.setOwnedBinding(alias, keymap.Binding{Mode: "prompt.normal", Keys: "<enter>", Action: "overlay"}, false)
	retained := map[string]bool{}
	e.retainOwnerCallbacks(retained, map[string]bool{})
	if !retained["base"] || !retained["overlay"] {
		t.Fatal("covered callback was not retained")
	}
	e.removeOwnerRegistrations("extension")
	registry, err := keymap.New(e.manifest.Config.Keymaps)
	if err != nil {
		t.Fatal(err)
	}
	if got := registry.Lookup("prompt.normal", []string{"enter"}); got.Action != "base" {
		t.Fatalf("original mapping not restored: %+v", got)
	}
}

func TestExplicitBindingChangesSurvivePackageRemoval(t *testing.T) {
	for _, change := range []string{"replace", "remove", "unchanged"} {
		t.Run(change, func(t *testing.T) {
			e := ownershipFixture()
			binding := keymap.Binding{Mode: "prompt.normal", Keys: "x", Action: "base"}
			id, _ := bindingIdentity(binding)
			e.setOwnedBinding(id, binding, false)
			e.owner = "extension"
			binding.Action = "extension"
			e.setOwnedBinding(id, binding, false)
			next := slices.Clone(e.manifest.Config.Keymaps)
			want := "base"
			if change == "replace" {
				next[0].Action, want = "user", "user"
			} else if change == "remove" {
				next, want = nil, ""
			}
			e.syncOwnerBindings(next, "config")
			e.manifest.Config.Keymaps = next
			e.removeOwnerRegistrations("extension")
			registry, err := keymap.New(e.manifest.Config.Keymaps)
			if err != nil {
				t.Fatal(err)
			}
			if got := registry.Lookup("prompt.normal", []string{"x"}); got.Action != want {
				t.Fatalf("%s restored incorrect mapping: got %q want %q", change, got.Action, want)
			}
		})
	}
}

func TestInvalidMappingsDoNotConsumeCallbackSlots(t *testing.T) {
	r := openTestRuntime(t, `
for i = 1, 600 do
  assert(not pcall(wraith.keymap.set, "invalid-mode", "x", function() end))
end
wraith.keymap.set("prompt.normal", "x", function() wraith.notify("valid") end)`)
	m := r.Manifest()
	if len(m.Callbacks) != 1 || len(m.Config.Keymaps) != 1 {
		t.Fatalf("invalid mappings retained callbacks: %d callbacks, %d mappings", len(m.Callbacks), len(m.Config.Keymaps))
	}
}

// TestADefaultKeyYieldsToTheUserAlone whatever comes first, in one mode or in all, and not to another package.
func TestADefaultKeyYieldsToTheUserAlone(t *testing.T) {
	const load = `
wraith.plugins.load("shells")
`
	mapped := func(mode, action string) string {
		return `wraith.keymap.set("` + mode + `", "<A-s>", "` + action + `") `
	}
	for name, c := range map[string]struct{ source, action string }{
		"nobody":             {load, "command.shell"},
		"user first":         {mapped("prompt.normal", "command.mine") + load, "command.mine"},
		"user later":         {load + mapped("prompt.normal", "command.mine"), "command.mine"},
		"all modes first":    {mapped("*", "command.mine") + load, "command.mine"},
		"all modes later":    {load + mapped("*", "command.mine"), "command.mine"},
		"another mode":       {mapped("chat.normal", "command.mine") + load, "command.shell"},
		"another key":        {`wraith.keymap.set("*", "<A-x>", "command.mine")` + load, "command.shell"},
		"all modes given up": {mapped("*", "command.mine") + `wraith.keymap.del("*", "<A-s>")` + load, "command.shell"},
		"another key later":  {load + `wraith.keymap.set("*", "<A-x>", "command.mine")`, "command.shell"},
		"no default at all":  {`wraith.plugins.load("other")` + mapped("*", "command.mine"), "command.other"},
		"another package":    {`wraith.plugins.load("other")` + load, "command.shell"},
		"package above":      {mapped("prompt.normal", "command.mine") + `wraith.plugins.load("other")` + load, "command.other"},
		"package unloaded":   {load + mapped("prompt.normal", "command.mine") + `wraith.plugins.unload("shells")`, "command.mine"},
		"user released":      {mapped("prompt.normal", "command.mine") + load + `wraith.keymap.release("prompt.normal", "<A-s>")`, "command.shell"},
		"user deleted":       {load + `wraith.keymap.del("prompt.normal", "<A-s>")`, ""},
	} {
		t.Run(name, func(t *testing.T) {
			r := openTestRuntime(t, `
package.preload.shells = function() return { setup = function()
 wraith.keymap.set("prompt.normal", "<A-s>", "command.shell", "a shell", { default = true })
end } end
package.preload.other = function() return { setup = function() wraith.keymap.set("prompt.normal", "<A-s>", "command.other") end } end
`+c.source)
			registry, err := keymap.New(r.Manifest().Config.Keymaps)
			if err != nil {
				t.Fatal(err)
			}
			keys, _ := keymap.Parse("<A-s>")
			if got := registry.Lookup("prompt.normal", keys); got.Action != c.action {
				t.Fatalf("%q instead of %q", got.Action, c.action)
			}
		})
	}
}
