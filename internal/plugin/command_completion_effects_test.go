package plugin

import (
	"slices"
	"strings"
	"testing"
)

const completionForbidden = "command completion cannot run actions or change input"

// effectCase pairs a Lua call with the effect it stages when no completion owns the callback.
type effectCase struct{ name, call, effect string }

// effectSnapshot carries the input identity that key replay needs from its callback context.
func effectSnapshot() map[string]any {
	return map[string]any{
		"target": strings.Repeat("a", 64), "session": map[string]any{"id": "session"}, "input": map[string]any{"mode": "prompt.insert"},
	}
}

// refuseCompletionEffects catches each call inside a completer, which then still returns its items.
// the same script under an ordinary command stages the effect, so the refusal belongs to the completion alone.
func refuseCompletionEffects(t *testing.T, e *engine, cases []effectCase) {
	t.Helper()
	e, r, request := completionActorOn(t, e, scriptedCompleter, `
wraith.commands.create("control", function(ctx)
	return reply_script(ctx)
end)
`)
	control, _ := r.Manifest().LookupCommand("control")
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			call, result := runCompletionScriptIn(t, e, r, request, effectSnapshot(), `
local ok, message = pcall(function()
	`+test.call+`
end)
effect_error = ok and "allowed" or tostring(message)
return {}`)
			if raised := luaText(e, "effect_error"); !strings.Contains(raised, completionForbidden) || len(result.Effects) != 1 {
				t.Fatalf("completer was not refused %s before staging: %q, %+v", test.effect, raised, result.Effects)
			}
			requireCompletionItems(t, r, call, result, request.Completion.Query, []CompletionItem{})

			ordinary := invokeDeferredRequest(t, e, r, control.Binding.Callback, "", effectSnapshot())
			if ordinary.Err != nil || luaText(e, "effect_error") != "allowed" || !slices.Equal(stagedNames(ordinary), []string{test.effect}) {
				t.Fatalf("ordinary command did not stage %s: %+v, %q", test.effect, ordinary, luaText(e, "effect_error"))
			}
		})
	}
}

// TestCompletionEffectsForbidInputAndActions uses a host that offers none of the input actions.
// the literal names and the window prefix are then the only rule between the completer and each effect.
func TestCompletionEffectsForbidInputAndActions(t *testing.T) {
	refuseCompletionEffects(t, commandAdmissionFixture(t), []effectCase{
		{"host action", `wraith.action("command.q")`, "command.q"},
		{"plugin command action", `wraith.action("command.ordinary")`, "command.ordinary"},
		{"prompt", `wraith.prompt.set("changed")`, "prompt.set"},
		{"input feed", `wraith.input.feed("x")`, "input.feed"},
		{"input mode", `wraith.input.set_mode("normal")`, "input.set_mode"},
		{"window focus", `wraith.windows.focus(1)`, "window.focus_id"},
		{"window split", `wraith.windows.split()`, "window.split_horizontal"},
		{"window close", `wraith.windows.close(1)`, "window.close_id"},
		{"command run", `wraith.commands.run("ordinary")`, "command.execute"},
		{"key replay", `wraith.keymap.replay("x", ctx)`, "keymap.replay"},
	})
}

// TestCompletionEffectsForbidHostActions reaches the same effects by name on a host that offers them as actions.
func TestCompletionEffectsForbidHostActions(t *testing.T) {
	e := completionEngine(t, []string{"command.q", "prompt.set", "input.feed", "input.set_mode", "window.focus_id"})
	refuseCompletionEffects(t, e, []effectCase{
		{"command.q", `wraith.action("command.q")`, "command.q"},
		{"command.ordinary", `wraith.action("command.ordinary")`, "command.ordinary"},
		{"prompt.set", `wraith.action("prompt.set", "changed")`, "prompt.set"},
		{"input.feed", `wraith.action("input.feed", "x")`, "input.feed"},
		{"input.set_mode", `wraith.action("input.set_mode", "normal")`, "input.set_mode"},
		{"window.focus_id", `wraith.action("window.focus_id", "1")`, "window.focus_id"},
	})
}

// TestCompletionEffectsAllowObservationAndBackgroundWork keeps what a completer needs to compute and report.
func TestCompletionEffectsAllowObservationAndBackgroundWork(t *testing.T) {
	e, r, request := completionActorFixture(t, scriptedCompleter, "")
	call, result := runCompletionScript(t, e, r, request, `
wraith.notify("working")
wraith.schedule(function() end)
wraith.events.emit("test.completion", { phase = "listing" })
wraith.timer.start(1000, function() end)
return { { text = "kept", from = 7, to = 17 } }`)
	if !slices.Equal(stagedNames(result), []string{"notify", "schedule.callback", "event.emit", "resource.activate"}) {
		t.Fatalf("completer lost an allowed effect: %v", stagedNames(result))
	}
	for _, effect := range result.Effects {
		if effect.Invocation != call.ID {
			t.Fatalf("allowed effect lost its request: %+v", effect)
		}
	}
	requireCompletionItems(t, r, call, result, request.Completion.Query, []CompletionItem{{Text: "kept", From: 7, To: 17}})
}

// TestCompletionEffectsFailWhenUncaught fails the request once and keeps nothing the completer staged before the
// refusal.
func TestCompletionEffectsFailWhenUncaught(t *testing.T) {
	e, r, request := completionActorFixture(t, scriptedCompleter, "")
	for name, call := range map[string]string{
		"action": `wraith.action("command.q")`, "prompt": `wraith.prompt.set("changed")`, "window": `wraith.windows.split()`, "command": `wraith.commands.run("ordinary")`,
	} {
		t.Run(name, func(t *testing.T) {
			functions := len(e.functions)
			native, result := runCompletionScript(t, e, r, request, `
wraith.commands.create("leaked", function() end)
wraith.notify("leaked")
`+call+`
return {}`)
			requireCompletionFailure(t, native, result, completionForbidden)
			if _, leaked := e.manifest.LookupCommand("leaked"); leaked || e.rollback != nil || len(e.functions) != functions {
				t.Fatal("refused completer kept registry changes")
			}
		})
	}
}
