package plugin

import "testing"

// TestCapturedCommandExecutionKeepsPhaseGuards prevents stored functions from bypassing lifecycle restrictions.
func TestCapturedCommandExecutionKeepsPhaseGuards(t *testing.T) {
	for _, scope := range []string{"setup", "metadata", "pure", "closing"} {
		t.Run(scope, func(t *testing.T) {
			e := moduleProviderFixture(t)
			e.L.SetContext(t.Context())
			if err := e.L.DoString(`
wraith.commands.create("probe", function() end)
local run, replay = wraith.commands.run, wraith.commands.replay
assert(wraith.commands.get("probe").kind == "plugin")
function attempt()
	assert(not pcall(run, "probe"))
	assert(not pcall(replay, "probe", {
		argument = "",
		argument_truncated = false,
		command = { name = "probe", typed_name = "probe", bang = false, origin = "action", source_origin = "action" },
		target = string.rep("a", 64),
		session = { id = "session" },
		input = { mode = "prompt.normal" },
	}))
end
`); err != nil {
				t.Fatal(err)
			}
			e.setup, e.pureHook, e.closing = scope == "setup", scope == "pure", scope == "closing"
			if scope == "metadata" {
				e.moduleResolving = []string{"outer"}
			}
			err := e.L.DoString(`
attempt()
`)
			e.setup, e.pureHook, e.closing, e.moduleResolving = false, false, false, nil
			if err != nil || len(e.effects) != 0 {
				t.Fatalf("captured command escaped %s: effects=%+v error=%v", scope, e.effects, err)
			}
			if scope == "metadata" && e.moduleViolation == nil || scope == "pure" && e.hookViolation == nil {
				t.Fatal("caught effect lost its sticky violation")
			}
		})
	}
}

// TestPendingCommandRetainsCallbackUntilDiscard keeps typed destinations alive through callback pruning.
func TestPendingCommandRetainsCallbackUntilDiscard(t *testing.T) {
	e := moduleProviderFixture(t)
	e.L.SetContext(t.Context())
	if err := e.L.DoString(`
wraith.commands.create("probe", function() end)
wraith.commands.run("probe")
assert(wraith.commands.release("probe"))
`); err != nil {
		t.Fatal(err)
	}
	if len(e.effects) != 1 || len(e.manifest.Commands) != 0 {
		t.Fatal("fixture did not leave a pending effect without a registration")
	}
	call, ok := e.effects[0].Data.(CommandCall)
	if !ok {
		t.Fatal("command effect omitted its typed destination")
	}
	e.pruneCallbacks()
	if e.functions[call.Binding.Callback] == nil {
		t.Fatal("pruning discarded a pending typed destination")
	}
	e.effects = nil
	e.pruneCallbacks()
	if e.functions[call.Binding.Callback] != nil {
		t.Fatal("discarded command retained an unregistered callback")
	}
}
