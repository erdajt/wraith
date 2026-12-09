package plugin

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

// TestNativeCommandCatalogBuildsIndependentSortedEntries keeps native identities separate from general actions.
func TestNativeCommandCatalogBuildsIndependentSortedEntries(t *testing.T) {
	actions := []string{"prompt.send", "command.q!", "command.help", "command.?", "command.q!", "window.close", "command.q", "command.", "command.Bad", "command.bad space", "command." + strings.Repeat("x", 81)}
	before := slices.Clone(actions)
	catalog := NativeCommandCatalog(actions)
	want := []string{"?", "help", "q", "q!"}
	if len(catalog) != len(want) || !slices.Equal(actions, before) {
		t.Fatal("native catalog changed input or retained duplicate actions")
	}
	for index, name := range want {
		entry := catalog[index]
		if entry.Binding != (CommandBinding{Kind: "native", Name: name, LookupName: name}) || entry.Description != "" || entry.NeedsArgument || entry.Bang {
			t.Fatalf("native metadata changed for %q: %+v", name, entry)
		}
	}
	catalog[0].Binding.Name = "changed"
	again := NativeCommandCatalog(actions)
	if again[0].Binding.Name != "?" {
		t.Fatal("native catalog shares mutable entries across calls")
	}
	if len(NativeCommandCatalog(nil)) != 0 {
		t.Fatal("empty action list invented native commands")
	}
}

// TestCommandCatalogResolvesExactTokensBeforeBang preserves literal aliases, native force commands and case.
func TestCommandCatalogResolvesExactTokensBeforeBang(t *testing.T) {
	scan := CommandBinding{Kind: "plugin", Name: "scan", LookupName: "scan", Callback: "scan-callback", Owner: "owner", Lease: "lease"}
	alias, literal, quiet, scout, force := scan, scan, scan, scan, scan
	alias.LookupName, literal.LookupName, scout.LookupName = "Scan", "Scan!", "Scout"
	quiet.Name, quiet.LookupName, quiet.Callback = "quiet", "Quiet", "quiet-callback"
	force.Name, force.LookupName, force.Callback = "force!", "Force", "force-callback"
	catalog := NativeCommandCatalog([]string{"command.q", "command.q!", "command.?"})
	catalog = append(catalog,
		CommandEntry{Binding: scan, Description: "scan", NeedsArgument: true, Bang: true},
		CommandEntry{Binding: alias, Description: "scan", NeedsArgument: true, Bang: true},
		CommandEntry{Binding: literal, Description: "literal", Bang: true},
		CommandEntry{Binding: scout, Bang: true},
		CommandEntry{Binding: quiet, Description: "quiet"},
		CommandEntry{Binding: force, Bang: true},
	)
	slices.SortFunc(catalog, func(a, b CommandEntry) int { return strings.Compare(a.Binding.LookupName, b.Binding.LookupName) })
	manifest := Manifest{CommandCatalog: catalog}
	before := slices.Clone(catalog)
	for _, test := range []struct {
		token, lookup string
		bang, denied  bool
	}{
		{"scan", "scan", false, false},
		{"scan!", "scan", true, false},
		{"Scan", "Scan", false, false},
		{"Scan!", "Scan!", false, false},
		{"Scout!", "Scout", true, false},
		{"Scan!!", "", false, true},
		{"Quiet!", "", false, true},
		{"Force", "Force", false, false},
		{"Force!", "", false, true},
		{"q!", "q!", false, false},
		{"q!!", "", false, true},
		{"?", "?", false, false},
		{"?!", "", false, true},
		{"absent!", "", false, true},
		{"SCAN", "", false, true},
		{"absent", "", false, true},
		{"", "", false, true},
	} {
		t.Run(test.token, func(t *testing.T) {
			entry, bang, err := manifest.ResolveCommand(test.token)
			if test.denied {
				if err == nil || !reflect.DeepEqual(entry, (CommandEntry{})) || bang {
					t.Fatalf("unresolved token produced a destination: %+v bang=%t error=%v", entry, bang, err)
				}
				return
			}
			if err != nil || entry.Binding.LookupName != test.lookup || bang != test.bang {
				t.Fatalf("unexpected command resolution: %+v bang=%t error=%v", entry, bang, err)
			}
			exact, exists := manifest.LookupCommand(test.token)
			if exists != !test.bang || exists && !reflect.DeepEqual(exact, entry) {
				t.Fatal("exact lookup parsed an optional suffix or selected a different definition")
			}
		})
	}
	if !reflect.DeepEqual(manifest.CommandCatalog, before) {
		t.Fatal("lookup mutated the accepted catalog")
	}
	entry, ok := manifest.LookupCommand("Scan")
	if !ok || entry.Binding != alias || !entry.NeedsArgument || entry.Description != "scan" {
		t.Fatal("alias lookup lost canonical identity or display hints")
	}
	entry.Binding.Name = "changed"
	unchanged, _ := manifest.LookupCommand("Scan")
	if unchanged.Binding != alias {
		t.Fatal("returned entry can mutate the accepted catalog")
	}
}
