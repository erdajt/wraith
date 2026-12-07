package plugin

import (
	"slices"
	"strings"
	"testing"

	"github.com/erdajt/wraith/internal/keymap"
)

// completerMappingFixture gives Lua the private id, as a plugin that guessed the serial would hold it.
func completerMappingFixture(t *testing.T, setup string) (*engine, *Runtime, CommandEntry) {
	t.Helper()
	e, r, _ := completionActorFixture(t, countingCompleter, setup)
	entry, _ := r.Manifest().LookupCommand("probe")
	setLuaText(e, "complete_id", entry.Complete)
	setLuaText(e, "mapping_target", entry.Complete)
	return e, r, entry
}

// completerMapped reports whether any owner layer or visible keymap names the id.
func completerMapped(e *engine, id string) bool {
	for _, layers := range e.bindingLayers {
		if slices.ContainsFunc(layers, func(layer ownedBinding) bool { return layer.binding.Action == id }) {
			return true
		}
	}
	return slices.ContainsFunc(e.manifest.Config.Keymaps, func(binding keymap.Binding) bool { return binding.Action == id })
}

// TestCompletionRoleRejectsConfigKeymap rejects the mapping at the callback's registry check, not at the call.
func TestCompletionRoleRejectsConfigKeymap(t *testing.T) {
	e, r, entry := completerMappingFixture(t, `
wraith.commands.create("map", function()
	wraith.keymap.set("prompt.normal", "x", mapping_target)
end)
`)
	mapper, _ := r.Manifest().LookupCommand("map")
	setLuaText(e, "mapping_target", "command.probe")
	result := invokeDeferredRequest(t, e, r, mapper.Binding.Callback, "", nil)
	if result.Err != nil || result.Manifest == nil {
		t.Fatalf("ordinary action mapping did not stage: %+v", result)
	}
	publishDeferredResult(t, e, r, true, nil)

	setLuaText(e, "mapping_target", entry.Complete)
	layers, keymaps := len(e.bindingLayers), slices.Clone(e.manifest.Config.Keymaps)
	result = invokeDeferredRequest(t, e, r, mapper.Binding.Callback, "", nil)
	if result.Err == nil || !strings.Contains(result.Err.Error(), "unknown action "+entry.Complete) || result.Manifest != nil {
		t.Fatalf("completer mapping was staged: %+v", result)
	}
	if completerMapped(e, entry.Complete) || len(e.bindingLayers) != layers || !slices.Equal(e.manifest.Config.Keymaps, keymaps) || e.rollback != nil {
		t.Fatal("rejected mapping left registry state behind")
	}
	if e.functions[entry.Complete] == nil || slices.Contains(e.manifest.Callbacks, entry.Complete) {
		t.Fatal("rejected mapping released or exposed the completer")
	}
}

// TestCompletionRoleRejectsRequestKeymap covers host configuration, which reaches the registry without a Lua call.
func TestCompletionRoleRejectsRequestKeymap(t *testing.T) {
	e, r, entry := completerMappingFixture(t, "")
	ordinary, _ := r.Manifest().LookupCommand("ordinary")
	forged := e.manifest.Config
	forged.Keymaps = append(slices.Clone(forged.Keymaps), keymap.Binding{Mode: "prompt.normal", Keys: "x", Action: entry.Complete, Description: "forged"})

	reply, err := r.Submit(ordinary.Binding.Callback, "", nil, forged)
	if err != nil {
		t.Fatal(err)
	}
	result := invokeQueued(t, e, r, queuedRequest{request: <-r.queue, reply: reply})
	if result.Err == nil || !strings.Contains(result.Err.Error(), "unknown action "+entry.Complete) || result.Manifest != nil {
		t.Fatalf("request keymap published a completer: %+v", result)
	}
	if completerMapped(e, entry.Complete) || e.rollback != nil || e.functions[entry.Complete] == nil {
		t.Fatal("rejected request keymap changed the registry")
	}

	// staged by hand, the binding marks the id retained; the append site must still keep it private.
	e.syncOwnerBindings(forged.Keymaps, "config")
	e.manifest.Config = forged
	e.refreshManifest()
	if !completerMapped(e, entry.Complete) || e.functions[entry.Complete] == nil {
		t.Fatal("fixture did not retain the completer through a keymap")
	}
	if slices.Contains(e.manifest.Callbacks, entry.Complete) || !slices.Contains(e.manifest.Callbacks, entry.Binding.Callback) {
		t.Fatalf("keymap retention changed the public callback list: %v", e.manifest.Callbacks)
	}
	if err := e.validateRegistry(); err == nil || !strings.Contains(err.Error(), "unknown action "+entry.Complete) {
		t.Fatalf("registry accepted a completer keymap: %v", err)
	}
}

// TestCompletionRoleRejectsHiddenKeymapLayer checks a layer that another owner's valid mapping covers.
func TestCompletionRoleRejectsHiddenKeymapLayer(t *testing.T) {
	e, r, entry := completerMappingFixture(t, `
package.preload.upper = function()
	return {
		setup = function() end,
		cover = function()
			wraith.keymap.set("prompt.normal", "x", "command.q")
		end,
	}
end
wraith.plugins.load("upper")
wraith.commands.create("cover", function()
	wraith.keymap.set("prompt.normal", "x", mapping_target)
	cover_result = pcall(wraith.plugins.call, "upper", "cover") and "covered" or "refused"
end)
`)
	cover, _ := r.Manifest().LookupCommand("cover")
	id, err := bindingIdentity(keymap.Binding{Mode: "prompt.normal", Keys: "x"})
	if err != nil {
		t.Fatal(err)
	}

	setLuaText(e, "mapping_target", "command.probe")
	result := invokeDeferredRequest(t, e, r, cover.Binding.Callback, "", nil)
	if result.Err != nil || result.Manifest == nil || luaText(e, "cover_result") != "covered" {
		t.Fatalf("ordinary covered mapping did not stage: %+v", result)
	}
	if layers := e.bindingLayers[id]; len(layers) != 2 || layers[0].binding.Action != "command.probe" || layers[1].binding.Action != "command.q" {
		t.Fatalf("fixture did not hide the lower layer: %+v", layers)
	}
	publishDeferredResult(t, e, r, false, nil)
	if len(e.bindingLayers[id]) != 0 {
		t.Fatal("rejected control publication kept its layers")
	}

	// the nested call validates while the completer layer is hidden under a valid top mapping.
	setLuaText(e, "mapping_target", entry.Complete)
	result = invokeDeferredRequest(t, e, r, cover.Binding.Callback, "", nil)
	if luaText(e, "cover_result") != "refused" {
		t.Fatal("hidden completer layer passed the covering owner's registry check")
	}
	if result.Err == nil || !strings.Contains(result.Err.Error(), "unknown action "+entry.Complete) || result.Manifest != nil {
		t.Fatalf("visible completer layer was staged: %+v", result)
	}
	if completerMapped(e, entry.Complete) || len(e.bindingLayers[id]) != 0 || slices.Contains(e.manifest.Callbacks, entry.Complete) {
		t.Fatal("rejected layers left registry state behind")
	}
}

// TestCompletionRoleRejectsBufferKeymap keeps a retained function from standing in for a mapping action.
func TestCompletionRoleRejectsBufferKeymap(t *testing.T) {
	e, _, entry := completerMappingFixture(t, "")
	staged := len(e.effects)
	if err := e.L.DoString(`
local buffer = wraith.buffers.create({ lines = { "shared" } })
wraith.buffers.set_keymap(buffer, "buffer.normal", "y", "command.probe")
local revision = wraith.buffers.get(buffer).revision
local ok, message = pcall(wraith.buffers.set_keymap, buffer, "buffer.normal", "z", complete_id)
assert(not ok and tostring(message):find("unknown buffer mapping action: " .. complete_id, 1, true))
assert(not pcall(wraith.buffers.set_keymap, buffer, "buffer.normal", "z", "lua.complete.retired"))
assert(wraith.buffers.get(buffer).revision == revision)
`); err != nil {
		t.Fatal(err)
	}
	if len(e.effects) != staged+2 || e.functions[entry.Complete] == nil {
		t.Fatalf("refused mapping emitted a surface mutation or released the completer: %+v", e.effects[staged:])
	}
	for _, effect := range e.effects[staged:] {
		if mutation, ok := effect.Data.(SurfaceMutation); !ok || mutation.Binding != nil && mutation.Binding.Action == entry.Complete {
			t.Fatalf("buffer mapping staged a completer: %+v", effect)
		}
	}
}

// TestCompletionRoleStaysOutOfActions keeps the id out of the action namespace.
func TestCompletionRoleStaysOutOfActions(t *testing.T) {
	e, _, entry := completerMappingFixture(t, "")
	staged := len(e.effects)
	if e.actions[entry.Complete] || !e.actions["command.probe"] {
		t.Fatal("action namespace exposed the completer or lost its command")
	}
	if err := e.L.DoString(`
local ok, message = pcall(wraith.action, complete_id)
assert(not ok and tostring(message):find("unknown action: " .. complete_id, 1, true))
wraith.action("command.probe")
`); err != nil {
		t.Fatal(err)
	}
	if len(e.effects) != staged+1 || e.effects[staged].Name != "command.probe" {
		t.Fatalf("refused action emitted an effect: %+v", e.effects[staged:])
	}
}
