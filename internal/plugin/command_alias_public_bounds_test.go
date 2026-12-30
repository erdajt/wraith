package plugin

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/erdajt/wraith/internal/config"
)

// openNativeAliasRuntime supplies explicit native tokens for public collision and capacity tests.
func openNativeAliasRuntime(t *testing.T, source string) *Runtime {
	t.Helper()
	directory := t.TempDir()
	if err := os.WriteFile(filepath.Join(directory, "init.lua"), []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	runtime, err := openAt(t.Context(), directory, config.Default(), []string{"command.q", "command.q!", "command.?"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(runtime.Close)
	return runtime
}

// TestPublicAliasCapacityIncludesNativeAndHiddenClaims permits restoration without exceeding the reserved union.
func TestPublicAliasCapacityIncludesNativeAndHiddenClaims(t *testing.T) {
	r := openNativeAliasRuntime(t, `
for index = 1, 56 do
	local aliases = {}
	for alias = 1, 8 do
		aliases[alias] = "A" .. index .. "." .. alias
	end
	wraith.commands.create("entry-" .. index, function() end, "bounded", { aliases = aliases })
end
package.preload.cover = function()
	return {
		setup = function()
			wraith.commands.create("entry-1", function() end, "cover", { replace = true })
		end,
	}
end
wraith.commands.create("last", function(ctx)
	if ctx.argument == "hide" then
		wraith.plugins.load("cover")
	elseif ctx.argument == "restore" then
		wraith.plugins.unload("cover")
	elseif ctx.argument == "overflow" then
		local ok, err = pcall(wraith.commands.create, "overflow", function() end)
		assert(not ok and string.find(err, "token limit", 1, true))
		wraith.notify("refused")
	else
		wraith.commands.create("last", function()
			wraith.notify("replacement")
		end, "replacement", { replace = true, aliases = { "New1", "New2", "New3", "New4" } })
	end
end, "last", { aliases = { "Old1", "Old2", "Old3", "Old4" } })
`)
	initial := r.Manifest()
	if len(initial.CommandCatalog) != 512 || len(initial.Commands) != 57 || len(initial.Callbacks) != 57 {
		t.Fatalf("exact native-inclusive bound was not admitted: catalog=%d commands=%d callbacks=%d", len(initial.CommandCatalog), len(initial.Commands), len(initial.Callbacks))
	}
	hidden := false
	for _, operation := range []string{"hide", "overflow", "restore", "overflow", "replace"} {
		m := r.Manifest()
		entry, _ := m.LookupCommand("last")
		pending, err := r.SubmitCommand(CommandCall{Binding: entry.Binding, TypedName: "last", Argument: operation, Origin: "action", SourceOrigin: "action"}, nil, m.Config, "")
		if err != nil {
			t.Fatal(err)
		}
		result := receiveResult(t, pending)
		if result.Err != nil || result.Manifest == nil {
			t.Fatalf("capacity operation %s failed: %+v", operation, result)
		}
		if err := r.Acknowledge(result.Revision, true); err != nil {
			t.Fatal(err)
		}
		current := r.Manifest()
		if operation == "hide" {
			hidden = true
		} else if operation == "restore" {
			hidden = false
		}
		want := 512
		if hidden {
			want -= 8
		}
		if len(current.CommandCatalog) != want || len(current.Commands) != 57 {
			t.Fatalf("%s changed reserved command capacity: catalog=%d commands=%d", operation, len(current.CommandCatalog), len(current.Commands))
		}
		if operation == "overflow" && (len(current.Callbacks) != len(m.Callbacks) || len(result.Effects) != 1 || result.Effects[0].Argument != "refused") {
			t.Fatal("513th token consumed a callback or failed to report refusal")
		}
	}
	current := r.Manifest()
	if _, ok := current.LookupCommand("Old1"); ok {
		t.Fatal("same-owner replacement retained obsolete alias reservations")
	}
	entry, ok := current.LookupCommand("New4")
	if !ok {
		t.Fatal("replacement did not reclaim its previous alias capacity")
	}
	pending, err := r.SubmitCommand(CommandCall{Binding: entry.Binding, TypedName: "New4", Origin: "action", SourceOrigin: "action"}, nil, current.Config, "")
	if err != nil {
		t.Fatal(err)
	}
	result := receiveResult(t, pending)
	if result.Err != nil || len(result.Effects) != 1 || result.Effects[0].Argument != "replacement" {
		t.Fatalf("capacity changes damaged restored alias execution: %+v", result)
	}
}
