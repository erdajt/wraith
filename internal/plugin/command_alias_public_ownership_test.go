package plugin

import (
	"reflect"
	"testing"
)

// TestPublicAliasRegistrationReservesHiddenIdentities rejects cross-kind claims without losing restored owners.
func TestPublicAliasRegistrationReservesHiddenIdentities(t *testing.T) {
	r := openNativeAliasRuntime(t, `
wraith.commands.create("probe", function()
	wraith.notify("original")
end, "original", { aliases = { "shortcut" } })
wraith.commands.create("reserved", function() end)
package.preload.cover = function()
	return {
		setup = function()
			wraith.commands.create("probe", function() end, "cover", { replace = true })
			wraith.commands.delete("reserved")
		end,
	}
end
wraith.plugins.load("cover")
assert(wraith.commands.get("shortcut") == nil and wraith.commands.get("reserved") == nil)
wraith.commands.create("check", function(ctx)
	if ctx.argument == "restore" then
		wraith.plugins.unload("cover")
		assert(wraith.commands.get("shortcut").name == "probe")
		assert(wraith.commands.get("reserved").name == "reserved")
		return
	end
	assert(
		not pcall(wraith.commands.create, "candidate", function() end, "", { aliases = { "probe" }, replace = true })
	)
	assert(
		not pcall(wraith.commands.create, "candidate", function() end, "", { aliases = { "reserved" }, replace = true })
	)
	assert(not pcall(wraith.commands.create, "shortcut", function() end, "", { replace = true }))
	assert(not pcall(wraith.commands.create, "candidate", function() end, "", { aliases = { "shortcut" } }))
	assert(not pcall(wraith.commands.create, "candidate", function() end, "", { aliases = { "q" } }))
	wraith.notify("refused")
end)
`)
	before := r.Manifest()
	entry, _ := before.LookupCommand("check")
	call := CommandCall{Binding: entry.Binding, TypedName: "check", Origin: "action", SourceOrigin: "action"}
	pending, err := r.SubmitCommand(call, nil, before.Config, "")
	if err != nil {
		t.Fatal(err)
	}
	result := receiveResult(t, pending)
	if result.Err != nil || result.Manifest == nil || len(result.Effects) != 1 || result.Effects[0].Argument != "refused" {
		t.Fatalf("retained identity refusal failed: %+v", result)
	}
	if !reflect.DeepEqual(result.Manifest.CommandCatalog, before.CommandCatalog) || !reflect.DeepEqual(result.Manifest.Commands, before.Commands) || !reflect.DeepEqual(result.Manifest.Callbacks, before.Callbacks) {
		t.Fatal("refused public registration allocated or replaced owned definitions")
	}
	if err := r.Acknowledge(result.Revision, true); err != nil {
		t.Fatal(err)
	}
	call.Argument = "restore"
	pending, err = r.SubmitCommand(call, nil, r.Manifest().Config, "")
	if err != nil {
		t.Fatal(err)
	}
	result = receiveResult(t, pending)
	if result.Err != nil || result.Manifest == nil {
		t.Fatalf("refusal damaged owner restoration: %+v", result)
	}
	if err := r.Acknowledge(result.Revision, true); err != nil {
		t.Fatal(err)
	}
	current := r.Manifest()
	alias, _ := current.LookupCommand("shortcut")
	pending, err = r.SubmitCommand(CommandCall{Binding: alias.Binding, TypedName: "shortcut", Origin: "action", SourceOrigin: "action"}, nil, current.Config, "")
	if err != nil {
		t.Fatal(err)
	}
	result = receiveResult(t, pending)
	if result.Err != nil || len(result.Effects) != 1 || result.Effects[0].Argument != "original" {
		t.Fatalf("hidden alias was not restored intact: %+v", result)
	}
}
