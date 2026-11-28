package plugin

import (
	"strings"
	"testing"
)

// TestKeyReplayDetachesInputIdentity keeps retained context out of deferred effects.
func TestKeyReplayDetachesInputIdentity(t *testing.T) {
	r := openTestRuntime(t, `wraith.commands.create("replay", function(ctx)
	assert(wraith.capabilities.keymap_replay)
	wraith.keymap.replay("<C-w>v", ctx)
	ctx.target = "changed"
	ctx.session.id = "changed"
	ctx.input.mode = "prompt.insert"
end)`)
	manifest := r.Manifest()
	ctx := map[string]any{
		"target":  strings.Repeat("ab", 32),
		"session": map[string]any{"id": "session", "messages": []string{"private conversation"}},
		"input":   map[string]any{"mode": "chat.normal", "count": "7"},
	}
	pending, err := r.Submit(manifest.Commands[0].Callback, "", ctx, manifest.Config)
	if err != nil {
		t.Fatal(err)
	}
	result := receiveResult(t, pending)
	if result.Err != nil || len(result.Effects) != 1 {
		t.Fatalf("replay callback: %+v", result)
	}
	effect := result.Effects[0]
	want := KeyReplay{Target: strings.Repeat("ab", 32), Session: "session", Mode: "chat.normal"}
	if effect.Name != "keymap.replay" || effect.Argument != "<C-w>v" || effect.Data != want || effect.Owner == "" || effect.Lease == "" {
		t.Fatalf("replay lost its original identity or owner: %+v", effect)
	}
}

// TestKeyReplayRejectsMalformedContext rejects coercions without retaining partial effects.
func TestKeyReplayRejectsMalformedContext(t *testing.T) {
	r := openTestRuntime(t, `wraith.commands.create("replay", function()
	local function context()
		return { target = string.rep("a", 64), session = { id = "session" }, input = { mode = "chat.normal" } }
	end
	for _, keys in ipairs({ false, 42, "", "<missing>", string.rep("x", 17), string.rep("x", 257) }) do
		assert(not pcall(wraith.keymap.replay, keys, context()))
	end
	for _, change in ipairs({
		function(c)
			c.target = nil
		end,
		function(c)
			c.target = 42
		end,
		function(c)
			c.target = string.rep("A", 64)
		end,
		function(c)
			c.target = string.rep("z", 64)
		end,
		function(c)
			c.target = string.rep("a", 63)
		end,
		function(c)
			c.session = false
		end,
		function(c)
			c.session.id = 42
		end,
		function(c)
			c.session.id = ""
		end,
		function(c)
			c.session.id = "a\0b"
		end,
		function(c)
			c.session.id = string.rep("a", 257)
		end,
		function(c)
			c.input = false
		end,
		function(c)
			c.input.mode = 42
		end,
		function(c)
			c.input.mode = "*"
		end,
		function(c)
			c.input.mode = "normal"
		end,
	}) do
		local ctx = context()
		change(ctx)
		assert(not pcall(wraith.keymap.replay, "x", ctx))
	end
	wraith.notify("validated")
end)`)
	manifest := r.Manifest()
	pending, err := r.Submit(manifest.Commands[0].Callback, "", nil, manifest.Config)
	if err != nil {
		t.Fatal(err)
	}
	result := receiveResult(t, pending)
	if result.Err != nil || len(result.Effects) != 1 || result.Effects[0].Name != "notify" {
		t.Fatalf("malformed replay emitted an effect: %+v", result)
	}
}

// TestKeyReplayRestrictedScopes keeps captured functions subject to runtime guards.
func TestKeyReplayRestrictedScopes(t *testing.T) {
	for _, scope := range []string{"setup", "closing", "pure", "metadata"} {
		t.Run(scope, func(t *testing.T) {
			e := moduleProviderFixture(t)
			e.L.SetContext(t.Context())
			if err := e.L.DoString(`local replay = wraith.keymap.replay
function attempt()
	return pcall(
		replay,
		"x",
		{ target = string.rep("a", 64), session = { id = "session" }, input = { mode = "chat.normal" } }
	)
end`); err != nil {
				t.Fatal(err)
			}
			e.setup, e.closing, e.pureHook = scope == "setup", scope == "closing", scope == "pure"
			if scope == "metadata" {
				e.moduleResolving = []string{"outer"}
			}
			err := e.L.DoString(`assert(not attempt())`)
			e.setup, e.closing, e.pureHook, e.moduleResolving = false, false, false, nil
			if err != nil || len(e.effects) != 0 {
				t.Fatalf("replay escaped %s: %v", scope, err)
			}
			if scope == "pure" && e.hookViolation == nil || scope == "metadata" && e.moduleViolation == nil {
				t.Fatal("caught replay lost its scope violation")
			}
		})
	}
}

// TestKeyReplaySharesEffectBudget bounds replay alongside ordinary callback actions.
func TestKeyReplaySharesEffectBudget(t *testing.T) {
	r := openTestRuntime(t, `wraith.commands.create("replay", function()
	local ctx = { target = string.rep("a", 64), session = { id = "session" }, input = { mode = "chat.normal" } }
	for i = 1, 32 do
		wraith.keymap.replay("x", ctx)
		wraith.notify("paired")
	end
	assert(not pcall(wraith.keymap.replay, "x", ctx))
end)`)
	manifest := r.Manifest()
	pending, err := r.Submit(manifest.Commands[0].Callback, "", nil, manifest.Config)
	if err != nil {
		t.Fatal(err)
	}
	result := receiveResult(t, pending)
	if result.Err != nil || len(result.Effects) != 64 {
		t.Fatalf("unexpected replay batch: %+v", result)
	}
}
