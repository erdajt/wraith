package plugin

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// TestPublicAliasReplayWaitsForReplacementPublication carries the original spelling and input through a real loader.
func TestPublicAliasReplayWaitsForReplacementPublication(t *testing.T) {
	for _, origin := range []string{"colon", "slash", "action", "literal"} {
		for _, accepted := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/accepted=%t", origin, accepted), func(t *testing.T) {
				r := openTestRuntime(t, `
package.preload.destination = function()
	return {
		setup = function()
			wraith.commands.create("probe", function(ctx)
				assert(ctx.command.origin == "replay" and ctx.command.name == "probe")
				wraith.notify(ctx.argument)
			end, "final", { aliases = { "Probe", "Literal!", "shortcut" }, replace = true, bang = true })
		end,
	}
end
wraith.commands.create("probe", function(ctx)
	wraith.plugins.load("destination")
	wraith.commands.replay("probe", ctx)
end, "placeholder", { aliases = { "Probe", "Literal!", "shortcut" }, bang = true })
`)
				typed, lookup, source, bang := "Probe!", "Probe", origin, true
				if origin == "action" {
					typed = "Probe"
				} else if origin == "literal" {
					typed, lookup, source, bang = "Literal!", "Literal!", "colon", false
				}
				m := r.Manifest()
				entry, _ := m.LookupCommand(lookup)
				call := CommandCall{Binding: entry.Binding, TypedName: typed, Bang: bang, Origin: source, SourceOrigin: source, Argument: " \t'original\n雪  "}
				input := CommandInput{Target: strings.Repeat("a", 64), Session: "session", Mode: "prompt.normal"}
				snapshot := map[string]any{"target": input.Target, "session": map[string]any{"id": input.Session}, "input": map[string]any{"mode": input.Mode}}
				pending, err := r.SubmitCommand(call, snapshot, m.Config, "")
				if err != nil {
					t.Fatal(err)
				}
				result := receiveResult(t, pending)
				if result.Err != nil || result.Manifest == nil || len(result.Effects) != 1 {
					t.Fatalf("loader replay did not stage: %+v", result)
				}
				replay, ok := result.Effects[0].Data.(CommandCall)
				current, _ := result.Manifest.LookupCommand(lookup)
				if !ok || replay.Binding != current.Binding || replay.Binding.Callback == call.Binding.Callback || replay.Binding.Owner == result.Effects[0].Owner || replay.TypedName != typed || replay.Bang != bang || replay.Origin != "replay" || replay.SourceOrigin != source || replay.Argument != call.Argument || replay.Input == nil || *replay.Input != input {
					t.Fatalf("loader changed original context or destination ownership: %+v", replay)
				}
				if queued, err := r.SubmitCommand(replay, snapshot, m.Config, ""); err == nil || queued != nil {
					t.Fatal("unpublished replay destination entered the queue")
				}
				if err := r.Acknowledge(result.Revision, accepted); err != nil {
					t.Fatal(err)
				}
				pending, err = r.SubmitCommand(replay, snapshot, r.Manifest().Config, "")
				if !accepted {
					if err == nil || pending != nil || !reflect.DeepEqual(r.Manifest().CommandCatalog, m.CommandCatalog) {
						t.Fatal("rejected replay publication retained its replacement")
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				result = receiveResult(t, pending)
				if result.Err != nil || len(result.Effects) != 1 || result.Effects[0].Argument != call.Argument {
					t.Fatalf("accepted alias replay did not reach replacement: %+v", result)
				}
			})
		}
	}
}

// TestPublicAliasReplayRejectsLostOrFalseCanonicalClaims rolls back loaders that cannot retain the original lookup.
func TestPublicAliasReplayRejectsLostOrFalseCanonicalClaims(t *testing.T) {
	for _, mode := range []string{"omitted", "stolen", "masquerade"} {
		t.Run(mode, func(t *testing.T) {
			r := openTestRuntime(t, `
wraith.commands.create("probe", function(ctx)
	local aliases = ctx.mode == "omitted" and {} or { "Probe", "shortcut" }
	wraith.commands.create("probe", function() end, "replacement", { aliases = aliases, replace = true })
	if ctx.mode == "stolen" then
		wraith.commands.create("other", function() end, "claimant", { aliases = { "Probe" }, replace = true })
	end
	if ctx.mode == "masquerade" then
		ctx.command.name = "shortcut"
		wraith.commands.replay("shortcut", ctx)
	else
		wraith.commands.replay("probe", ctx)
	end
end, "placeholder", { aliases = { "Probe", "shortcut" } })
`)
			before := r.Manifest()
			entry, _ := before.LookupCommand("Probe")
			call := CommandCall{Binding: entry.Binding, TypedName: "Probe", Origin: "colon", SourceOrigin: "colon"}
			snapshot := map[string]any{"mode": mode, "target": strings.Repeat("b", 64), "session": map[string]any{"id": "session"}, "input": map[string]any{"mode": "prompt.normal"}}
			pending, err := r.SubmitCommand(call, snapshot, before.Config, "")
			if err != nil {
				t.Fatal(err)
			}
			result := receiveResult(t, pending)
			if result.Err == nil || result.Manifest != nil || len(result.Effects) != 0 {
				t.Fatalf("invalid alias replay escaped its callback: %+v", result)
			}
			current := r.Manifest()
			if !reflect.DeepEqual(current.CommandCatalog, before.CommandCatalog) || !reflect.DeepEqual(current.Callbacks, before.Callbacks) {
				t.Fatal("failed alias replay published a partial replacement")
			}
		})
	}
}
