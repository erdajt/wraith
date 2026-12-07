package plugin

import (
	"reflect"
	"slices"
	"testing"
)

// TestReleasePreservesOtherOwners removes hidden layers without replacing their neighbors.
func TestReleasePreservesOtherOwners(t *testing.T) {
	e := moduleProviderFixture(t)
	e.L.SetContext(t.Context())
	run := func(source string) {
		t.Helper()
		if err := e.L.DoString(source); err != nil {
			t.Fatal(err)
		}
	}

	run(`
for _, name in ipairs({ "base", "temporary", "newer" }) do
	package.preload[name] = function()
		return {
			setup = function()
				wraith.commands.create("inspect", function() end, "layer", { replace = true })
				wraith.keymap.set("prompt.normal", "<C-m>", function() end)
			end,
		}
	end
	wraith.plugins.load(name)
end
`)
	topCommand, topBinding := e.manifest.Commands[0], e.manifest.Config.Keymaps[0]
	e.owner = e.packages["temporary"].owner
	run(`assert(wraith.commands.release("inspect"))
assert(wraith.keymap.release("prompt.normal", "<enter>"))
assert(not wraith.commands.release("inspect"))
assert(not wraith.keymap.release("prompt.normal", "<enter>"))`)
	e.refreshManifest()
	if !reflect.DeepEqual(e.manifest.Commands[0], topCommand) || e.manifest.Config.Keymaps[0] != topBinding || len(e.functions) != 4 {
		t.Fatal("releasing a hidden layer changed its neighbors or retained its callbacks")
	}

	e.removeOwnerRegistrations(e.packages["newer"].owner)
	if e.callbackOwners[e.manifest.Commands[0].Callback] != e.packages["base"].owner || e.callbackOwners[e.manifest.Config.Keymaps[0].Action] != e.packages["base"].owner {
		t.Fatal("newer owner removal did not restore the original layer")
	}
	e.owner = e.packages["temporary"].owner
	run(`wraith.commands.delete("inspect")
wraith.keymap.del("prompt.normal", "<enter>")
assert(wraith.commands.release("inspect"))
assert(wraith.keymap.release("prompt.normal", "<enter>"))`)
	if len(e.manifest.Commands) != 1 || len(e.manifest.Config.Keymaps) != 1 {
		t.Fatal("releasing deletion layers did not recover the underlying definitions")
	}

	e.owner = e.packages["base"].owner
	run(`wraith.keymap.set("chat.normal", "<enter>", function() end)
assert(wraith.keymap.release("prompt.normal", "<C-m>"))
assert(wraith.commands.release("inspect"))`)
	e.refreshManifest()
	if len(e.manifest.Commands) != 0 || len(e.functions) != 1 || len(e.manifest.Config.Keymaps) != 1 || e.manifest.Config.Keymaps[0].Mode != "chat.normal" {
		t.Fatal("release retained removed callbacks or changed another key mode")
	}

	e.builtins["command.quit"] = true
	e.actions["command.quit"] = true
	run(`wraith.commands.create("quit", function() end, "override", {replace=true})
assert(wraith.commands.release("quit"))`)
	if !e.actions["command.quit"] {
		t.Fatal("release removed the built-in fallback")
	}
}

// TestReleasePublicationRestoresPlaceholders exercises accepted and rejected lifecycle handoffs.
func TestReleasePublicationRestoresPlaceholders(t *testing.T) {
	for _, outcome := range []string{"reject", "error", "accept"} {
		t.Run(outcome, func(t *testing.T) {
			r := openTestRuntime(t, `
package.preload.replacement = function() return {setup=function()
 wraith.commands.create("inspect", function() wraith.notify("new") end)
 wraith.keymap.set("prompt.normal", "<enter>", function() wraith.notify("new") end)
end} end
wraith.commands.create("change", function(ctx)
 assert(wraith.commands.release("inspect"))
 assert(wraith.keymap.release("prompt.normal", "<enter>"))
 wraith.plugins.load("replacement")
 if ctx.outcome == "error" then error("failed handoff") end
end)
wraith.commands.create("inspect", function() wraith.notify("old") end)
wraith.keymap.set("prompt.normal", "<C-m>", function() wraith.notify("old") end)`)
			before := r.Manifest()
			pending, err := r.Submit(before.Commands[0].Callback, "", map[string]any{"outcome": outcome}, before.Config)
			if err != nil {
				t.Fatal(err)
			}
			result := receiveResult(t, pending)
			if outcome == "error" {
				if result.Err == nil || result.Manifest != nil {
					t.Fatalf("failed handoff published changes: %+v", result)
				}
			} else {
				if result.Err != nil || result.Manifest == nil {
					t.Fatalf("missing handoff publication: %+v", result)
				}
				if err := r.Acknowledge(result.Revision, outcome == "accept"); err != nil {
					t.Fatal(err)
				}
			}

			current, want := r.Manifest(), "old"
			if outcome == "accept" {
				want = "new"
			} else if !slices.Equal(current.Callbacks, before.Callbacks) {
				t.Fatal("rollback lost the placeholder callbacks")
			}
			for _, callback := range []string{current.Commands[1].Callback, current.Config.Keymaps[0].Action} {
				pending, err := r.Submit(callback, "", nil, current.Config)
				if err != nil {
					t.Fatal(err)
				}
				result := receiveResult(t, pending)
				if result.Err != nil || result.Manifest != nil || len(result.Effects) != 1 || result.Effects[0].Argument != want {
					t.Fatalf("handoff callback: %+v, want %q", result, want)
				}
			}
		})
	}
}

// TestReleaseCapturedFunctionsKeepGuards rejects restricted mutations before touching layers.
func TestReleaseCapturedFunctionsKeepGuards(t *testing.T) {
	for _, scope := range []string{"metadata", "pure", "closing"} {
		t.Run(scope, func(t *testing.T) {
			e := moduleProviderFixture(t)
			e.L.SetContext(t.Context())
			if err := e.L.DoString(`wraith.commands.create("inspect", function() end)
wraith.keymap.set("prompt.normal", "x", function() end)
local command, mapping = wraith.commands.release, wraith.keymap.release
function mutate()
 assert(not pcall(command, "inspect"))
 assert(not pcall(mapping, "prompt.normal", "x"))
end`); err != nil {
				t.Fatal(err)
			}
			e.pureHook, e.closing = scope == "pure", scope == "closing"
			if scope == "metadata" {
				e.moduleResolving = []string{"outer"}
			}
			err := e.L.DoString(`mutate()`)
			e.pureHook, e.closing, e.moduleResolving = false, false, nil
			if err != nil || len(e.manifest.Commands) != 1 || len(e.manifest.Config.Keymaps) != 1 {
				t.Fatalf("captured release escaped %s: %v", scope, err)
			}
			if scope == "metadata" && e.moduleViolation == nil || scope == "pure" && e.hookViolation == nil {
				t.Fatal("caught release lost its sticky violation")
			}
		})
	}
}

// TestReleaseRejectsInvalidIdentities keeps malformed requests separate from absent layers.
func TestReleaseRejectsInvalidIdentities(t *testing.T) {
	r := openTestRuntime(t, `
assert(wraith.capabilities.owned_registration_release)
for _, name in ipairs({"", "bad name", "A", string.rep("a", 81)}) do
 assert(not pcall(wraith.commands.release, name))
end
assert(not pcall(wraith.keymap.release, "bad-mode", "x"))
assert(not pcall(wraith.keymap.release, "prompt.normal", "<bad-key>"))
assert(not wraith.commands.release("absent"))
assert(not wraith.keymap.release("prompt.normal", "x"))`)
	if len(r.Manifest().Callbacks) != 0 {
		t.Fatal("invalid release retained callbacks")
	}
}

// TestReleaseCaughtMethodFailureRestoresItsLayers preserves the caller's accepted changes.
func TestReleaseCaughtMethodFailureRestoresItsLayers(t *testing.T) {
	r := openTestRuntime(t, `
package.preload.temporary = function() return {
 setup=function()
  wraith.commands.create("inspect", function() wraith.notify("kept") end)
  wraith.keymap.set("prompt.normal", "x", function() wraith.notify("kept") end)
 end,
 remove=function()
  assert(wraith.commands.release("inspect"))
  assert(wraith.keymap.release("prompt.normal", "x"))
  error("restore inner transaction")
 end,
} end
wraith.plugins.load("temporary")
wraith.commands.create("change", function()
 assert(not pcall(wraith.plugins.call, "temporary", "remove"))
 wraith.commands.create("surviving", function() end)
end)`)
	before := r.Manifest()
	pending, err := r.Submit(before.Commands[1].Callback, "", nil, before.Config)
	if err != nil {
		t.Fatal(err)
	}
	result := receiveResult(t, pending)
	if result.Err != nil || result.Manifest == nil || len(result.Manifest.Commands) != 3 {
		t.Fatalf("outer transaction did not survive caught failure: %+v", result)
	}
	if err := r.Acknowledge(result.Revision, true); err != nil {
		t.Fatal(err)
	}
	current := r.Manifest()
	if !reflect.DeepEqual(current.Commands[0], before.Commands[0]) || !slices.Equal(current.Config.Keymaps, before.Config.Keymaps) {
		t.Fatal("caught method failure removed the package's registrations")
	}
}
