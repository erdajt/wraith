package plugin

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// TestPublicAliasPublicationRechecksQueuedClaims distinguishes registry epochs from managed exact-lookup validation.
func TestPublicAliasPublicationRechecksQueuedClaims(t *testing.T) {
	for _, managed := range []bool{false, true} {
		for _, change := range []string{"accepted theft", "rejected theft", "unrelated"} {
			t.Run(fmt.Sprintf("managed=%t/%s", managed, change), func(t *testing.T) {
				r := openTestRuntime(t, `
wraith.providers.register("custom", { models = function() end, show = function() end, chat = function() end })
local original_calls = 0
wraith.commands.create("probe", function(ctx)
	original_calls = original_calls + 1
	assert(ctx.command.name == "probe")
	wraith.notify("original:" .. ctx.argument .. ":" .. original_calls)
end, "original", { aliases = { "Probe" } })
package.preload.claimant = function()
	return {
		setup = function()
			wraith.commands.create("other", function(ctx)
				assert(ctx.command.name == "other" and ctx.command.typed_name == "Probe")
				wraith.notify("claimant:" .. ctx.argument)
			end, "claimant", { aliases = { "Probe" }, replace = true })
		end,
	}
end
wraith.commands.create("change", function(ctx)
	if ctx.theft then
		wraith.plugins.load("claimant")
	else
		wraith.commands.create("unrelated", function() end, "", { aliases = { "Unrelated" } })
	end
end)
`)
				m := r.Manifest()
				original, _ := m.LookupCommand("Probe")
				canonical, _ := m.LookupCommand("probe")
				invocationID := ""
				if managed {
					invocation, _ := beginTestInvocation(t, r, "null")
					invocationID = invocation.ID
				}
				changer, _ := m.LookupCommand("change")
				pending, err := r.Submit(changer.Binding.Callback, "", map[string]any{"theft": change != "unrelated"}, m.Config)
				if err != nil {
					t.Fatal(err)
				}
				staged := receiveResult(t, pending)
				if staged.Err != nil || staged.Manifest == nil {
					t.Fatalf("alias change failed to stage: %+v", staged)
				}
				visible, _ := r.Manifest().LookupCommand("Probe")
				kept, _ := staged.Manifest.LookupCommand("probe")
				if !reflect.DeepEqual(visible, original) || !reflect.DeepEqual(kept, canonical) {
					t.Fatal("pending alias theft changed acceptance or covered the canonical callback")
				}
				proposedName := "Probe"
				if change == "unrelated" {
					proposedName = "Unrelated"
				}
				proposed, _ := staged.Manifest.LookupCommand(proposedName)
				fresh := CommandCall{Binding: proposed.Binding, TypedName: proposedName, Origin: "action", SourceOrigin: "action"}
				if queued, err := r.SubmitCommand(fresh, nil, m.Config, ""); err == nil || queued != nil {
					t.Fatal("unpublished alias destination reached the actor")
				}
				call := CommandCall{Binding: original.Binding, TypedName: "Probe", Argument: "  'opaque\t雪  ", Origin: "slash", SourceOrigin: "slash"}
				queued, err := r.SubmitCommand(call, nil, m.Config, invocationID)
				if err != nil {
					t.Fatal(err)
				}
				accepted := change != "rejected theft"
				if err := r.Acknowledge(staged.Revision, accepted); err != nil {
					t.Fatal(err)
				}
				result := receiveResult(t, queued)
				if accepted && (!managed || change == "accepted theft") {
					diagnostic := "registrations changed"
					if managed {
						diagnostic = "command definition changed"
					}
					if result.Err == nil || !strings.Contains(result.Err.Error(), diagnostic) || len(result.Effects) != 0 {
						t.Fatalf("queued alias escaped publication validation: %+v", result)
					}
					if managed && r.InvocationValid(invocationID) {
						t.Fatal("failed managed alias retained its invocation")
					}
				} else if result.Err != nil || len(result.Effects) != 1 || result.Effects[0].Argument != "original:"+call.Argument+":1" || result.Invocation != invocationID {
					t.Fatalf("unchanged alias lost queued execution: %+v", result)
				}
				if change != "accepted theft" {
					return
				}
				if queued, err := r.SubmitCommand(call, nil, m.Config, ""); err == nil || queued != nil {
					t.Fatal("retired alias claim passed new request admission")
				}
				for _, name := range []string{"probe", "Probe"} {
					current := r.Manifest()
					entry, _ := current.LookupCommand(name)
					pending, err := r.SubmitCommand(CommandCall{Binding: entry.Binding, TypedName: name, Argument: "fresh", Origin: "action", SourceOrigin: "action"}, nil, current.Config, "")
					if err != nil {
						t.Fatal(err)
					}
					result := receiveResult(t, pending)
					want := "original:fresh:1"
					if name == "Probe" {
						want = "claimant:fresh"
					}
					if result.Err != nil || len(result.Effects) != 1 || result.Effects[0].Argument != want {
						t.Fatalf("fresh canonical or claimed alias failed: %+v", result)
					}
				}
			})
		}
	}
}
