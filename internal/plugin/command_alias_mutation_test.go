package plugin

import (
	"fmt"
	"reflect"
	"testing"
)

// TestPublicAliasMutationRequiresCanonicalIdentity refuses visible and hidden aliases without disturbing their owners.
func TestPublicAliasMutationRequiresCanonicalIdentity(t *testing.T) {
	for _, hidden := range []bool{false, true} {
		t.Run(fmt.Sprint(hidden), func(t *testing.T) {
			r := openNativeAliasRuntime(t, fmt.Sprintf(`
package.preload.destination = function()
	return {
		setup = function()
			wraith.commands.create(
				"probe",
				function() end,
				"original",
				{ aliases = { "shortcut", "q" }, replace = true }
			)
		end,
	}
end
package.preload.cover = function()
	return {
		setup = function()
			wraith.commands.create("probe", function() end, "cover", { replace = true })
		end,
	}
end
wraith.plugins.load("destination")
if %t then
	wraith.plugins.load("cover")
end
wraith.commands.create("check", function()
	for _, name in ipairs({ "shortcut", "q" }) do
		assert(not pcall(wraith.commands.delete, name))
		assert(not pcall(wraith.commands.release, name))
	end
	wraith.commands.delete("unclaimed")
	assert(not wraith.commands.release("unclaimed"))
	wraith.notify("intact")
end)
`, hidden))
			before := r.Manifest()
			entry, _ := before.LookupCommand("check")
			pending, err := r.Submit(entry.Binding.Callback, "", nil, before.Config)
			if err != nil {
				t.Fatal(err)
			}
			result := receiveResult(t, pending)
			if result.Err != nil || result.Manifest == nil || len(result.Effects) != 1 || result.Effects[0].Argument != "intact" {
				t.Fatalf("canonical mutation guard changed behavior: %+v", result)
			}
			if !reflect.DeepEqual(result.Manifest.Commands, before.Commands) || !reflect.DeepEqual(result.Manifest.CommandCatalog, before.CommandCatalog) || !reflect.DeepEqual(result.Manifest.Callbacks, before.Callbacks) {
				t.Fatal("alias mutation refusal allocated or deleted registration state")
			}
			if err := r.Acknowledge(result.Revision, true); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// TestPublicCanonicalReleaseSurvivesHiddenLayers keeps owned canonical identities usable beneath covers and tombstones.
func TestPublicCanonicalReleaseSurvivesHiddenLayers(t *testing.T) {
	r := openTestRuntime(t, `
package.preload.destination = function()
	return {
		setup = function()
			wraith.commands.create("probe", function() end, "base", { aliases = { "Probe" } })
		end,
		release = function()
			assert(wraith.commands.release("probe"))
		end,
	}
end
package.preload.cover = function()
	return {
		setup = function()
			wraith.commands.delete("probe")
		end,
		release = function()
			assert(wraith.commands.release("probe"))
		end,
	}
end
wraith.plugins.load("destination")
wraith.plugins.load("cover")
assert(wraith.commands.get("probe") == nil)
wraith.plugins.call("destination", "release")
wraith.plugins.call("cover", "release")
wraith.commands.create("probe", function()
	wraith.notify("recreated")
end, "new", { aliases = { "Probe" } })
`)
	m := r.Manifest()
	if len(m.Commands) != 1 || len(m.Commands[0].Aliases) != 1 {
		t.Fatal("hidden canonical release did not reclaim its identity")
	}
	entry, _ := m.LookupCommand("Probe")
	pending, err := r.SubmitCommand(CommandCall{Binding: entry.Binding, TypedName: "Probe", Origin: "action", SourceOrigin: "action"}, nil, m.Config, "")
	if err != nil {
		t.Fatal(err)
	}
	result := receiveResult(t, pending)
	if result.Err != nil || len(result.Effects) != 1 || result.Effects[0].Argument != "recreated" {
		t.Fatalf("reclaimed canonical alias did not execute: %+v", result)
	}
}
