package plugin

import (
	"fmt"
	"reflect"
	"testing"
)

// TestPublicCommandAliasesDetachRegistrationAndMetadata exposes exact aliases through one canonical callback.
func TestPublicCommandAliasesDetachRegistrationAndMetadata(t *testing.T) {
	r := openTestRuntime(t, `
assert(wraith.capabilities.command_aliases)
local aliases = { "Probe", "shortcut", "Tools.Probe" }
wraith.commands.create("probe", function(ctx)
	assert(ctx.command.name == "probe")
	wraith.notify(ctx.command.typed_name .. ":" .. ctx.argument)
end, "public aliases", { aliases = aliases, arguments = true, bang = true })
aliases[1] = "Changed"
local metadata = wraith.commands.get("Probe")
assert(metadata.name == "probe" and metadata.aliases[1] == "Probe")
metadata.aliases[1], metadata.visible_aliases[1] = "Changed", "Changed"
assert(wraith.commands.get("Probe").aliases[1] == "Probe")
assert(wraith.commands.get("Probe").visible_aliases[1] == "Probe")
assert(wraith.commands.get("PROBE") == nil and wraith.commands.get("Changed") == nil)
`)
	m := r.Manifest()
	if len(m.Commands) != 1 || len(m.Callbacks) != 1 || !reflect.DeepEqual(m.Commands[0].Aliases, []string{"Probe", "shortcut", "Tools.Probe"}) {
		t.Fatalf("aliases allocated separate commands or shared caller data: %+v", m.Commands)
	}
	canonical, ok := m.LookupCommand("probe")
	if !ok {
		t.Fatal("canonical command is missing")
	}
	for _, name := range []string{"Probe", "shortcut", "Tools.Probe"} {
		entry, ok := m.LookupCommand(name)
		want := canonical.Binding
		want.LookupName = name
		if !ok || entry.Binding != want || entry.Description != "public aliases" || !entry.NeedsArgument || !entry.Bang {
			t.Fatalf("alias lost definition metadata: %+v", entry)
		}
		call := CommandCall{Binding: entry.Binding, TypedName: name, Argument: "  opaque 雪  ", Origin: "action", SourceOrigin: "action"}
		pending, err := r.SubmitCommand(call, nil, m.Config, "")
		if err != nil {
			t.Fatal(err)
		}
		result := receiveResult(t, pending)
		if result.Err != nil || len(result.Effects) != 1 || result.Effects[0].Argument != name+":"+call.Argument {
			t.Fatalf("public alias did not reach its canonical callback: %+v", result)
		}
	}
}

// TestPublicCommandAliasOptionRefusalKeepsAllocations rejects malformed options before registering a callback.
func TestPublicCommandAliasOptionRefusalKeepsAllocations(t *testing.T) {
	for _, test := range []struct{ name, options string }{
		{"scalar", `{ aliases = false }`},
		{"sparse", `{ aliases = { [2] = "Probe" } }`},
		{"nonstring", `{ aliases = { 42 } }`},
		{"duplicate", `{ aliases = { "Probe", "Probe" } }`},
		{"self", `{ aliases = { "rejected" } }`},
		{"nine", `{ aliases = { "A", "B", "C", "D", "E", "F", "G", "H", "I" } }`},
		{"alias metatable", `{ aliases = setmetatable({ "Probe" }, {}) }`},
		{"options metatable", `setmetatable({ aliases = { "Probe" } }, {})`},
		{"invalid boolean", `{ aliases = { "Probe" }, bang = "true" }`},
		{"unknown field", `{ aliases = { "Probe" }, unknown = true }`},
	} {
		t.Run(test.name, func(t *testing.T) {
			r := openTestRuntime(t, fmt.Sprintf(`
assert(not pcall(wraith.commands.create, "rejected", function() end, "rejected", %s))
wraith.commands.create("kept", function()
	wraith.notify("kept")
end, "kept", { aliases = { "Kept" } })
`, test.options))
			m := r.Manifest()
			if len(m.Commands) != 1 || len(m.Callbacks) != 1 || m.Commands[0].Name != "kept" || len(m.CommandCatalog) != 2 {
				t.Fatalf("invalid options retained callback or catalog state: %+v", m.Commands)
			}
			entry, _ := m.LookupCommand("Kept")
			pending, err := r.SubmitCommand(CommandCall{Binding: entry.Binding, TypedName: "Kept", Origin: "action", SourceOrigin: "action"}, nil, m.Config, "")
			if err != nil {
				t.Fatal(err)
			}
			result := receiveResult(t, pending)
			if result.Err != nil || len(result.Effects) != 1 || result.Effects[0].Argument != "kept" {
				t.Fatalf("refused options damaged later alias dispatch: %+v", result)
			}
		})
	}
}

// TestPublicCommandAliasReplacementClearsOldClaims treats empty, nil and omitted alias lists consistently.
func TestPublicCommandAliasReplacementClearsOldClaims(t *testing.T) {
	for _, options := range []string{`{ replace = true }`, `{ replace = true, aliases = nil }`, `{ replace = true, aliases = {} }`} {
		t.Run(options, func(t *testing.T) {
			r := openTestRuntime(t, fmt.Sprintf(`
wraith.commands.create("probe", function() end, "old", { aliases = { "Probe" } })
wraith.commands.create("probe", function()
	wraith.notify("replacement")
end, "replacement", %s)
assert(wraith.commands.get("Probe") == nil)
assert(#wraith.commands.get("probe").aliases == 0)
`, options))
			m := r.Manifest()
			if len(m.Commands) != 1 || len(m.Commands[0].Aliases) != 0 || len(m.CommandCatalog) != 1 || m.CommandCatalog[0].Binding.LookupName != "probe" {
				t.Fatal("same-owner replacement retained old alias claims")
			}
		})
	}
}
