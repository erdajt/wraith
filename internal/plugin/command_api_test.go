package plugin

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/erdajt/wraith/internal/config"
)

// TestCommandInspectionDetachesOwnedAndNativeMetadata preserves exact definitions without granting mutation.
func TestCommandInspectionDetachesOwnedAndNativeMetadata(t *testing.T) {
	dir := t.TempDir()
	source := `
package.preload.probe = function()
	return {
		setup = function()
			wraith.commands.create("probe", function()
				wraith.notify("probe")
			end, "description", { bang = true, arguments = true })
		end,
	}
end
wraith.plugins.load("probe")
local first = wraith.commands.get("probe")
assert(first.kind == "plugin" and first.name == "probe" and first.bang and first.arguments)
assert(first.owner == wraith.plugins.identity("probe") and type(first.lease) == "string" and first.lease ~= "")
assert(first.description == "description" and type(first.definition) == "string")
local definition, lease = first.definition, first.lease
first.name, first.bang, first.definition, first.owner, first.lease = "changed", false, "changed", "changed", "changed"
local second = wraith.commands.get("probe")
assert(second.name == "probe" and second.bang and second.definition == definition and second.lease == lease)
assert(wraith.commands.get("probe!") == nil and wraith.commands.get("absent") == nil)
local native = wraith.commands.get("q!")
assert(native.kind == "native" and native.name == "q!" and native.definition == "native:q!" and native.bang == false)
assert(native.description == nil and native.arguments == nil and native.owner == nil and native.lease == nil)
assert(not pcall(wraith.commands.get))
assert(not pcall(wraith.commands.get, 3))
assert(not pcall(wraith.commands.get, "probe", "extra"))
assert(not pcall(wraith.commands.get, "bad name"))
local owner = second.owner
wraith.plugins.unload("probe")
assert(wraith.commands.get("probe") == nil)
wraith.plugins.load("probe")
local reloaded = wraith.commands.get("probe")
assert(reloaded.owner ~= owner and reloaded.lease ~= lease and reloaded.definition ~= definition)
wraith.commands.create("inspect", function()
	wraith.notify(wraith.commands.get("probe").definition)
end)
`
	if err := os.WriteFile(filepath.Join(dir, "init.lua"), []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	r, err := openAt(t.Context(), dir, config.Default(), []string{"command.q", "command.q!"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Close)
	m := r.Manifest()
	pending, err := r.Submit(m.Commands[1].Callback, "", nil, m.Config)
	if err != nil {
		t.Fatal(err)
	}
	result := receiveResult(t, pending)
	if result.Err != nil || result.Manifest != nil || len(result.Effects) != 1 || result.Effects[0].Argument != m.Commands[0].Callback {
		t.Fatalf("inspection mutated the command registry: %+v", result)
	}
}

// TestCommandRunFreezesRawArguments emits detached typed calls without executing destinations eagerly.
func TestCommandRunFreezesRawArguments(t *testing.T) {
	r := openTestRuntime(t, `
wraith.commands.create("probe", function(ctx)
	assert(ctx.command.origin == "action" and ctx.command.source_origin == "action")
	assert(ctx.command.typed_name == "probe" and ctx.command.bang)
	wraith.notify(ctx.argument)
end, "probe", { bang = true })
wraith.commands.create("call", function(ctx)
	local options = { argument = ctx.value, bang = true }
	assert(wraith.commands.run("probe", options) == nil)
	options.argument, options.bang = "changed", false
end)
`)
	m := r.Manifest()
	for _, argument := range []string{" \t'opaque\n\x00\x7f\u0085  ", strings.Repeat("雪", 2730) + "ab"} {
		pending, err := r.Submit(m.Commands[1].Callback, "", map[string]any{"value": argument}, m.Config)
		if err != nil {
			t.Fatal(err)
		}
		result := receiveResult(t, pending)
		if result.Err != nil || len(result.Effects) != 1 || result.Effects[0].Name != "command.execute" {
			t.Fatalf("run did not emit exactly one deferred command: %+v", result)
		}
		effect := result.Effects[0]
		call, ok := effect.Data.(CommandCall)
		if !ok || call.Binding != m.Commands[0].Binding() || call.Argument != argument || !call.Bang || call.TypedName != "probe" || call.Origin != "action" || call.SourceOrigin != "action" || call.Input != nil {
			t.Fatalf("run lost detached command data: %+v", effect)
		}
		if effect.Owner != m.Commands[1].Owner || effect.Lease != m.Commands[1].Lease {
			t.Fatal("effect lost its producer ownership")
		}
		pending, err = r.SubmitCommand(call, nil, m.Config, "")
		if err != nil {
			t.Fatal(err)
		}
		result = receiveResult(t, pending)
		if result.Err != nil || len(result.Effects) != 1 || result.Effects[0].Argument != argument {
			t.Fatalf("typed execution changed argument: %+v", result)
		}
	}
}

// TestCommandRunRejectsInvalidOptions rejects malformed requests before emitting any command.
func TestCommandRunRejectsInvalidOptions(t *testing.T) {
	r := openTestRuntime(t, `
wraith.commands.create("probe", function()
	error("must not execute")
end)
wraith.commands.create("literal!", function()
	error("must not execute")
end)
wraith.commands.create("check", function()
	local attempts = {
		function()
			wraith.commands.run()
		end,
		function()
			wraith.commands.run(3)
		end,
		function()
			wraith.commands.run("absent")
		end,
		function()
			wraith.commands.run("probe!")
		end,
		function()
			wraith.commands.run("probe", {}, "extra")
		end,
		function()
			wraith.commands.run("probe", false)
		end,
		function()
			wraith.commands.run("probe", { argument = 3 })
		end,
		function()
			wraith.commands.run("probe", { argument = string.char(255) })
		end,
		function()
			wraith.commands.run("probe", { argument = string.rep("x", 8193) })
		end,
		function()
			wraith.commands.run("probe", { bang = "true" })
		end,
		function()
			wraith.commands.run("probe", { bang = true })
		end,
		function()
			wraith.commands.run("literal!", { bang = true })
		end,
		function()
			wraith.commands.run("probe", { unknown = true })
		end,
		function()
			wraith.commands.run("probe", { [1] = true })
		end,
		function()
			wraith.commands.run("probe", setmetatable({}, { __index = { argument = "secret" } }))
		end,
	}
	for index, attempt in ipairs(attempts) do
		assert(not pcall(attempt), "accepted invalid request " .. index)
	end
	wraith.commands.run("probe")
	wraith.commands.run("probe", nil)
	wraith.commands.run("probe", { argument = "", bang = false })
end)
`)
	m := r.Manifest()
	pending, err := r.Submit(m.Commands[2].Callback, "", nil, m.Config)
	if err != nil {
		t.Fatal(err)
	}
	result := receiveResult(t, pending)
	if result.Err != nil || len(result.Effects) != 3 {
		t.Fatalf("invalid request emitted an effect or valid request failed: %+v", result)
	}
	for _, effect := range result.Effects {
		call, ok := effect.Data.(CommandCall)
		if effect.Name != "command.execute" || !ok || call.Argument != "" || call.Bang || call.Binding != m.Commands[0].Binding() {
			t.Fatalf("optional defaults changed: %+v", effect)
		}
	}
}
