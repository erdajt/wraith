package plugin

import "testing"

// TestPluginIdentityReadsLoadedGenerations observes lifecycle tokens without executing exported methods.
func TestPluginIdentityReadsLoadedGenerations(t *testing.T) {
	openTestRuntime(t, `local identity = wraith.plugins.identity
assert(wraith.capabilities.plugins_identity)
assert(identity("missing") == nil)
assert(not pcall(identity) and not pcall(identity, "missing", nil))
for _, value in ipairs({ false, 1, {}, function() end }) do
	assert(not pcall(identity, value))
end
assert(not pcall(identity, nil))

package.preload.tracked = function()
	assert(identity("tracked") == nil)
	return {
		setup = function()
			assert(identity("tracked") == nil)
		end,
		identity = function()
			error("exported identity must not execute")
		end,
	}
end
wraith.plugins.load("tracked")
local original = identity("tracked")
assert(type(original) == "string" and #original > 0)
assert(identity("tracked") == original)
package.loaded.tracked = {
	identity = function()
		error("poisoned module cache")
	end,
}
assert(identity("tracked") == original)

local observed = false
wraith.modules.provider(function(name)
	if name == "identity_probe" then
		observed = identity("tracked") == original
	end
	return nil
end)
package.preload.identity_probe = function()
	return true
end
assert(require("identity_probe") and observed)
wraith.plugins.unload("tracked")
assert(identity("tracked") == nil)
package.loaded.tracked = nil
wraith.plugins.load("tracked")
assert(identity("tracked") ~= original)

package.preload.failed = function()
	return {
		setup = function()
			assert(identity("failed") == nil)
			error("setup failed")
		end,
	}
end
assert(not pcall(wraith.plugins.load, "failed"))
assert(identity("failed") == nil)`)
}

// TestPluginIdentityRestoresRejectedGenerations retains accepted tokens without reusing discarded replacements.
func TestPluginIdentityRestoresRejectedGenerations(t *testing.T) {
	r := openTestRuntime(t, `local identity = wraith.plugins.identity
package.preload.tracked = function()
	return {
		setup = function(options)
			assert(identity("tracked") == nil)
			assert(not options.fail, "replacement failed")
		end,
	}
end
wraith.plugins.load("tracked")
local original, discarded = identity("tracked"), {}
wraith.commands.create("replace", function(ctx)
	wraith.plugins.unload("tracked")
	assert(identity("tracked") == nil)
	wraith.plugins.load("tracked", { fail = ctx.argument == "fail" })
	local token = identity("tracked")
	assert(token ~= original and not discarded[token])
	discarded[token] = true
	wraith.notify(token)
end, "replace", { arguments = true })
wraith.commands.create("verify", function(ctx)
	local current = identity("tracked")
	if ctx.argument == "original" then
		assert(current == original)
	else
		assert(current ~= original and discarded[current])
	end
end, "verify", { arguments = true })`)
	failed := submitManagerCommand(t, r, "replace", "fail")
	if failed.Err == nil || failed.Manifest != nil || len(failed.Effects) != 0 {
		t.Fatalf("failed replacement escaped rollback: %+v", failed)
	}
	managerCommand(t, r, "verify", "original")

	seen := map[string]bool{}
	for index := range 3 {
		result := submitManagerCommand(t, r, "replace", "")
		if result.Err != nil || result.Manifest == nil || len(result.Effects) != 1 || result.Effects[0].Name != "notify" {
			t.Fatalf("replacement publication failed: %+v", result)
		}
		token := result.Effects[0].Argument
		if token == "" || seen[token] {
			t.Fatalf("replacement reused token %q", token)
		}
		seen[token] = true
		accepted := index == 2
		if err := r.Acknowledge(result.Revision, accepted); err != nil {
			t.Fatal(err)
		}
		if accepted {
			managerCommand(t, r, "verify", "replacement")
		} else {
			managerCommand(t, r, "verify", "original")
		}
	}
}

// TestPluginIdentityKeepsStateQueryHookPolicy prevents captured references from bypassing pure hooks.
func TestPluginIdentityKeepsStateQueryHookPolicy(t *testing.T) {
	e := moduleResolutionFixture(t)
	if err := e.L.DoString(`captured = wraith.plugins.identity
package.preload.tracked = function()
	return { setup = function() end }
end
wraith.plugins.load("tracked")
assert(type(captured("tracked")) == "string")`); err != nil {
		t.Fatal(err)
	}
	e.pureHook = true
	if err := e.L.DoString(`assert(not pcall(captured, "tracked"))`); err != nil || e.hookViolation == nil {
		t.Fatal("identity query bypassed pure hook policy", err)
	}
	e.pureHook = false
}
