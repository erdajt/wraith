package plugin

import (
	"fmt"
	"reflect"
	"slices"
	"testing"
)

// TestCommandCatalogPublicationRequiresAcceptance keeps staged catalog identities out of the accepted snapshot.
func TestCommandCatalogPublicationRequiresAcceptance(t *testing.T) {
	for _, accepted := range []bool{false, true} {
		t.Run(fmt.Sprint(accepted), func(t *testing.T) {
			r := openTestRuntime(t, `
wraith.commands.create("probe", function()
	wraith.notify("original")
end, "original", { arguments = true, bang = true })
wraith.commands.create("change", function()
	wraith.commands.create("probe", function()
		wraith.notify("changed")
	end, "changed", { replace = true })
end)
`)
			before := r.Manifest()
			original, ok := before.LookupCommand("probe")
			if !ok || !original.Bang || !original.NeedsArgument || original.Description != "original" {
				t.Fatal("initial catalog omitted command metadata")
			}
			change, _ := before.LookupCommand("change")
			pending, err := r.Submit(change.Binding.Callback, "", nil, before.Config)
			if err != nil {
				t.Fatal(err)
			}
			result := receiveResult(t, pending)
			if result.Err != nil || result.Manifest == nil {
				t.Fatalf("catalog replacement failed to stage: %+v", result)
			}
			staged, ok := result.Manifest.LookupCommand("probe")
			if !ok || staged.Binding.Callback == original.Binding.Callback || staged.Bang || staged.NeedsArgument || staged.Description != "changed" {
				t.Fatal("staged catalog did not expose the replacement's full metadata")
			}
			if !reflect.DeepEqual(r.Manifest().CommandCatalog, before.CommandCatalog) {
				t.Fatal("staged catalog became visible before acceptance")
			}
			if err := r.Acknowledge(result.Revision, accepted); err != nil {
				t.Fatal(err)
			}
			want, text := original, "original"
			if accepted {
				want, text = staged, "changed"
			}
			current := r.Manifest()
			if got, ok := current.LookupCommand("probe"); !ok || !reflect.DeepEqual(got, want) {
				t.Fatal("publication decision selected the wrong catalog identity")
			}
			index := slices.IndexFunc(current.CommandCatalog, func(entry CommandEntry) bool { return entry.Binding.Name == "probe" })
			current.CommandCatalog[index].Binding.Callback = "mutated"
			if got, _ := r.Manifest().LookupCommand("probe"); !reflect.DeepEqual(got, want) {
				t.Fatal("returned manifest shares catalog storage with runtime")
			}

			pending, err = r.Submit(want.Binding.Callback, "", nil, before.Config)
			if err != nil {
				t.Fatal(err)
			}
			result = receiveResult(t, pending)
			if result.Err != nil || len(result.Effects) != 1 || result.Effects[0].Argument != text {
				t.Fatalf("catalog publication lost selected callback behavior: %+v", result)
			}
		})
	}
}
