package plugin

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

// FuzzCommandCatalogResolution preserves exact lookup and bounds optional suffix resolution.
func FuzzCommandCatalogResolution(f *testing.F) {
	for _, token := range []string{"", "Scan", "Scan!", "Scan!!", "scan", "scan!", "q!", "q!!", "?!", "Absent!", "scan\targument", "雪", "\xff"} {
		f.Add(token, true, true)
		f.Add(token, false, false)
	}
	f.Fuzz(func(t *testing.T, token string, bang, literal bool) {
		if len(token) > 256 {
			t.Skip()
		}
		binding := CommandBinding{Kind: "plugin", Name: "scan", LookupName: "Scan", Callback: "callback", Owner: "owner", Lease: "lease"}
		entries := NativeCommandCatalog([]string{"command.q", "command.q!", "command.?"})
		entries = append(entries, CommandEntry{Binding: binding, Bang: bang})
		binding.LookupName = "scan"
		entries = append(entries, CommandEntry{Binding: binding, Bang: bang})
		if literal {
			binding.LookupName = "Scan!"
			entries = append(entries, CommandEntry{Binding: binding, Bang: bang})
		}
		slices.SortFunc(entries, func(a, b CommandEntry) int { return strings.Compare(a.Binding.LookupName, b.Binding.LookupName) })
		manifest := Manifest{CommandCatalog: entries}
		before := slices.Clone(entries)
		exact, exists := manifest.LookupCommand(token)
		resolved, optional, err := manifest.ResolveCommand(token)
		if exists {
			if err != nil || optional || !reflect.DeepEqual(resolved, exact) {
				t.Fatal("exact token lost precedence")
			}
		} else if err == nil {
			if !optional || resolved.Binding.Kind != "plugin" || !resolved.Bang || strings.HasSuffix(resolved.Binding.LookupName, "!") || token != resolved.Binding.LookupName+"!" {
				t.Fatal("unresolved token escaped one optional suffix")
			}
			admitted, ok := manifest.LookupCommand(resolved.Binding.LookupName)
			if !ok || !reflect.DeepEqual(admitted, resolved) {
				t.Fatal("optional suffix invented a destination")
			}
		} else if optional || !reflect.DeepEqual(resolved, (CommandEntry{})) {
			t.Fatal("rejected token retained a destination")
		}
		if !reflect.DeepEqual(entries, before) {
			t.Fatal("resolution mutated the catalog")
		}
	})
}
