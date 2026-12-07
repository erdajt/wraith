package plugin

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// TestPublicAliasEffectsBindTheFinalClaim rejects alias theft without confusing it with canonical retirement.
func TestPublicAliasEffectsBindTheFinalClaim(t *testing.T) {
	for _, theft := range []bool{false, true} {
		t.Run(fmt.Sprint(theft), func(t *testing.T) {
			r := openTestRuntime(t, `
wraith.commands.create("probe", function(ctx)
	wraith.notify(ctx.argument)
end, "original", { aliases = { "Probe" } })
package.preload.claimant = function()
	return {
		setup = function(options)
			wraith.commands.create("other", function() end, "other", { aliases = { options.alias }, replace = true })
		end,
	}
end
wraith.commands.create("change", function(ctx)
	wraith.commands.run("Probe", { argument = "  unchanged 雪  " })
	wraith.plugins.load("claimant", { alias = ctx.theft and "Probe" or "Other" })
end)
`)
			before := r.Manifest()
			original, _ := before.LookupCommand("Probe")
			change, _ := before.LookupCommand("change")
			pending, err := r.Submit(change.Binding.Callback, "", map[string]any{"theft": theft}, before.Config)
			if err != nil {
				t.Fatal(err)
			}
			result := receiveResult(t, pending)
			if theft {
				if result.Err == nil || !strings.Contains(result.Err.Error(), "command destination changed") || result.Manifest != nil || len(result.Effects) != 0 {
					t.Fatalf("stolen alias escaped final staged validation: %+v", result)
				}
				current := r.Manifest()
				if !reflect.DeepEqual(before.CommandCatalog, current.CommandCatalog) || !reflect.DeepEqual(before.Callbacks, current.Callbacks) {
					t.Fatal("staged alias theft damaged accepted callback ownership")
				}
				return
			}
			if result.Err != nil || result.Manifest == nil || len(result.Effects) != 1 {
				t.Fatalf("unrelated alias change lost a valid run effect: %+v", result)
			}
			call, ok := result.Effects[0].Data.(CommandCall)
			if !ok || call.Binding != original.Binding || call.TypedName != "Probe" || call.Argument != "  unchanged 雪  " || call.Origin != "action" {
				t.Fatalf("run did not freeze the exact alias destination: %+v", result.Effects[0])
			}
			if err := r.Acknowledge(result.Revision, true); err != nil {
				t.Fatal(err)
			}
			pending, err = r.SubmitCommand(call, nil, r.Manifest().Config, "")
			if err != nil {
				t.Fatal(err)
			}
			result = receiveResult(t, pending)
			if result.Err != nil || len(result.Effects) != 1 || result.Effects[0].Argument != call.Argument {
				t.Fatalf("published alias run lost raw input: %+v", result)
			}
		})
	}
}
