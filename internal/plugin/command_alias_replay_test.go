package plugin

import (
	"fmt"
	"strings"
	"testing"
)

// TestAliasReplayPreservesOriginalLookup binds a replacement through the original spelling and input constraints.
func TestAliasReplayPreservesOriginalLookup(t *testing.T) {
	for _, test := range []struct {
		name, typed, origin string
		bang                bool
	}{
		{"colon", "Probe!", "colon", true},
		{"slash", "Probe!", "slash", true},
		{"action", "Probe", "action", true},
		{"literal", "Literal!", "colon", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			e := commandProjectionFixture(t)
			if err := e.L.DoString(`
wraith.commands.create("probe", function(ctx)
	saved = ctx
end, "placeholder", { bang = true })
`); err != nil {
				t.Fatal(err)
			}
			attachCommandAliases(t, e, "probe", "Probe", "Literal!", "shortcut")
			lookup := test.typed
			if test.bang && test.origin != "action" {
				lookup = strings.TrimSuffix(lookup, "!")
			}
			entry, _ := e.manifest.LookupCommand(lookup)
			call := CommandCall{Binding: entry.Binding, Argument: " \t'opaque\nλ  ", TypedName: test.typed, Bang: test.bang, Origin: test.origin, SourceOrigin: test.origin}
			data := []byte(fmt.Sprintf(`{"target":%q,"session":{"id":"session"},"input":{"mode":"prompt.normal"}}`, strings.Repeat("a", 64)))
			result := e.invoke(t.Context(), request{callback: call.Binding.Callback, command: &call, data: data, config: e.manifest.Config})
			if result.Err != nil {
				t.Fatal(result.Err)
			}
			e.L.SetContext(t.Context())
			if err := e.L.DoString(`
wraith.commands.create("probe", function(ctx)
	wraith.notify(ctx.argument)
end, "final", { replace = true, bang = true })
`); err != nil {
				t.Fatal(err)
			}
			attachCommandAliases(t, e, "probe", "Probe", "Literal!", "shortcut")
			current, _ := e.manifest.LookupCommand(lookup)
			if err := e.L.DoString(`
assert(not pcall(wraith.commands.replay, "Probe", saved))
saved.command.name = "shortcut"
assert(not pcall(wraith.commands.replay, "shortcut", saved))
saved.command.name = "probe"
wraith.commands.replay("probe", saved)
saved.argument, saved.command.typed_name, saved.session.id = "mutated", "mutated", "mutated"
`); err != nil {
				t.Fatal(err)
			}
			if len(e.effects) != 1 {
				t.Fatalf("replay emitted unexpected effects: %+v", e.effects)
			}
			replay, ok := e.effects[0].Data.(CommandCall)
			if !ok || replay.Binding != current.Binding || replay.Binding.Callback == call.Binding.Callback || replay.TypedName != test.typed || replay.Bang != test.bang || replay.SourceOrigin != test.origin || replay.Origin != "replay" || replay.Argument != call.Argument || replay.Input == nil || replay.Input.Session != "session" {
				t.Fatalf("replay changed its original context or destination: %+v", replay)
			}
			result = e.invoke(t.Context(), request{callback: replay.Binding.Callback, command: &replay, data: data, config: e.manifest.Config})
			if result.Err != nil || len(result.Effects) != 1 || result.Effects[0].Argument != call.Argument {
				t.Fatalf("replayed callback did not receive original argument: %+v", result)
			}
		})
	}
}

// TestAliasReplayRejectsLostClaims refuses canonical replacements that no longer own the original alias.
func TestAliasReplayRejectsLostClaims(t *testing.T) {
	for _, stolen := range []bool{false, true} {
		t.Run(fmt.Sprint(stolen), func(t *testing.T) {
			e := commandProjectionFixture(t)
			if err := e.L.DoString(`wraith.commands.create("probe", function() end, "", { bang = true })`); err != nil {
				t.Fatal(err)
			}
			attachCommandAliases(t, e, "probe", "Probe")
			if stolen {
				if err := e.L.DoString(`wraith.commands.create("other", function() end, "", { bang = true })`); err != nil {
					t.Fatal(err)
				}
				attachCommandAliases(t, e, "other", "Probe")
			} else if err := e.L.DoString(`wraith.commands.create("probe", function() end, "", { replace = true, bang = true })`); err != nil {
				t.Fatal(err)
			}
			if err := e.L.DoString(`
local ctx = {
	argument = "private",
	argument_truncated = false,
	target = string.rep("a", 64),
	session = { id = "session" },
	input = { mode = "prompt.normal" },
	command = { name = "probe", typed_name = "Probe!", bang = true, origin = "slash", source_origin = "slash" },
}
assert(not pcall(wraith.commands.replay, "probe", ctx))
`); err != nil {
				t.Fatal(err)
			}
			if len(e.effects) != 0 {
				t.Fatal("lost alias claim emitted a replay effect")
			}
		})
	}
}

// TestNativeHelpReplayUsesExactIdentity permits the native help token without granting plugin punctuation names.
func TestNativeHelpReplayUsesExactIdentity(t *testing.T) {
	e := commandProjectionFixture(t)
	if err := e.L.DoString(`
wraith.commands.replay("?", {
	argument = "help",
	argument_truncated = false,
	target = string.rep("a", 64),
	session = { id = "session" },
	input = { mode = "prompt.normal" },
	command = { name = "?", typed_name = "?", bang = false, origin = "colon", source_origin = "colon" },
})
`); err != nil {
		t.Fatal(err)
	}
	if len(e.effects) != 1 {
		t.Fatal("native help replay did not emit exactly one effect")
	}
	call, ok := e.effects[0].Data.(CommandCall)
	if !ok || call.Binding != (CommandBinding{Kind: "native", Name: "?", LookupName: "?"}) || call.TypedName != "?" || call.Origin != "replay" || call.Argument != "help" || call.Validate() != nil {
		t.Fatalf("native help replay lost its identity: %+v", call)
	}
	call.Binding.Kind, call.Binding.Callback, call.Binding.Owner, call.Binding.Lease = "plugin", "callback", "owner", "lease"
	if call.Validate() == nil {
		t.Fatal("native help exception admitted a plugin punctuation identity")
	}
}
