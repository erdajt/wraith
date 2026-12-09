package plugin

import (
	"strings"
	"testing"
)

// TestQueuedCommandChecksVisibleDefinition rejects hidden callbacks even inside live invocations.
func TestQueuedCommandChecksVisibleDefinition(t *testing.T) {
	for _, managed := range []bool{false, true} {
		for _, test := range []struct {
			name              string
			accepted, replace bool
		}{{"replace", true, true}, {"reject", false, true}, {"unrelated", true, false}} {
			name := "ordinary"
			if managed {
				name = "invocation"
			}
			t.Run(name+"/"+test.name, func(t *testing.T) {
				r := openTestRuntime(t, `
wraith.providers.register("custom", {
	models = function() end,
	show = function() end,
	chat = function() end,
})
wraith.commands.create("probe", function()
	wraith.notify("original")
end)
package.preload.overlay = function()
	return {
		setup = function()
			wraith.commands.create("probe", function()
				wraith.notify("replacement")
			end, "replacement", { replace = true })
		end,
	}
end
wraith.commands.create("change", function(ctx)
	if ctx.replace then
		wraith.plugins.load("overlay")
	else
		wraith.commands.create("unrelated", function() end)
	end
end)
`)
				m := r.Manifest()
				id := ""
				if managed {
					invocation, _ := beginTestInvocation(t, r, "null")
					id = invocation.ID
				}
				pending, err := r.Submit(m.Commands[1].Callback, "", map[string]any{"replace": test.replace}, m.Config)
				if err != nil {
					t.Fatal(err)
				}
				change := receiveResult(t, pending)
				if change.Err != nil || change.Manifest == nil {
					t.Fatalf("replacement did not stage: %+v", change)
				}

				call := CommandCall{Binding: m.Commands[0].Binding(), TypedName: "probe", Origin: "action", SourceOrigin: "action"}
				queued, err := r.SubmitCommand(call, nil, m.Config, id)
				if err != nil {
					t.Fatal(err)
				}
				if err := r.Acknowledge(change.Revision, test.accepted); err != nil {
					t.Fatal(err)
				}
				result := receiveResult(t, queued)
				if test.accepted && (!managed || test.replace) {
					if result.Err == nil || len(result.Effects) != 0 {
						t.Fatalf("stale definition executed: %+v", result)
					}
					if managed && r.InvocationValid(id) {
						t.Fatal("stale command retained its managed invocation")
					}
				} else if result.Err != nil || len(result.Effects) != 1 || result.Effects[0].Argument != "original" || result.Invocation != id {
					t.Fatalf("unchanged definition lost original dispatch: %+v", result)
				}
				if test.accepted && test.replace {
					if _, err := r.SubmitCommand(call, nil, m.Config, ""); err == nil {
						t.Fatal("hidden definition passed accepted-registry admission")
					}
				}
			})
		}
	}
}

// TestCommandReplayDetachesInputAndSnapshot preserves original constraints while queued.
func TestCommandReplayDetachesInputAndSnapshot(t *testing.T) {
	r := openTestRuntime(t, `
wraith.commands.create("probe", function(ctx)
	assert(ctx.command.origin == "replay" and ctx.command.source_origin == "colon")
	assert(ctx.command.typed_name == "probe" and ctx.argument == "original")
	wraith.notify(ctx.session.id)
end)
wraith.commands.create("hold", function()
	wraith.commands.create("temporary", function() end)
end)
`)
	m := r.Manifest()
	pending, err := r.Submit(m.Commands[1].Callback, "", nil, m.Config)
	if err != nil {
		t.Fatal(err)
	}
	change := receiveResult(t, pending)
	if change.Err != nil || change.Manifest == nil {
		t.Fatalf("publication did not hold the actor: %+v", change)
	}
	input := &CommandInput{Target: strings.Repeat("a", 64), Session: "original", Mode: "prompt.normal"}
	call := CommandCall{Binding: m.Commands[0].Binding(), Argument: "original", TypedName: "probe", Origin: "replay", SourceOrigin: "colon", Input: input}
	snapshot := map[string]any{"target": input.Target, "session": map[string]any{"id": input.Session}, "input": map[string]any{"mode": input.Mode}}
	queued, err := r.SubmitCommand(call, snapshot, m.Config, "")
	if err != nil {
		t.Fatal(err)
	}
	input.Target, input.Session, input.Mode = "changed", "changed", "chat.normal"
	snapshot["session"].(map[string]any)["id"] = "changed"
	call.Argument = "changed"
	if err := r.Acknowledge(change.Revision, false); err != nil {
		t.Fatal(err)
	}

	result := receiveResult(t, queued)
	if result.Err != nil || len(result.Effects) != 1 || result.Effects[0].Argument != "original" {
		t.Fatalf("queued replay retained mutable input: %+v", result)
	}
}

// TestOrdinaryCallbacksDiscardSpoofedCommandMetadata keeps command context request-specific.
func TestOrdinaryCallbacksDiscardSpoofedCommandMetadata(t *testing.T) {
	r := openTestRuntime(t, `
local function check(ctx)
	assert(ctx.command == nil)
	wraith.notify("ordinary")
end
wraith.commands.create("probe", check)
wraith.events.on("plugin.probe", check)
`)
	m := r.Manifest()
	for _, event := range []string{"", "plugin.probe"} {
		callback := ""
		if event == "" {
			callback = m.Commands[0].Callback
		}
		pending, err := r.Submit(callback, event, map[string]any{"command": map[string]any{"name": "forged", "origin": "replay"}}, m.Config)
		if err != nil {
			t.Fatal(err)
		}
		result := receiveResult(t, pending)
		if result.Err != nil || len(result.Effects) != 1 || result.Effects[0].Argument != "ordinary" {
			t.Fatalf("generic callback retained spoofed command metadata: %+v", result)
		}
	}
}

// TestQueuedKeyCallbackRunsUnderTheNewKeyTable runs a key's callback queued across another callback's registration.
func TestQueuedKeyCallbackRunsUnderTheNewKeyTable(t *testing.T) {
	r := openTestRuntime(t, `
wraith.keymap.set("*", "<F1>", function() wraith.notify("pressed") end)
wraith.keymap.set("*", "<F2>", function() wraith.keymap.set("prompt.normal", "<F3>", function() end) end)
`)
	m := r.Manifest()
	registering, err := r.Submit(m.Callbacks[1], "", nil, m.Config)
	if err != nil {
		t.Fatal(err)
	}
	change := receiveResult(t, registering)
	if change.Err != nil || change.Manifest == nil {
		t.Fatalf("the registration did not stage: %+v", change)
	}
	queued, err := r.Submit(m.Callbacks[0], "", nil, m.Config)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Acknowledge(change.Revision, true); err != nil {
		t.Fatal(err)
	}
	result := receiveResult(t, queued)
	if result.Err != nil || len(result.Effects) != 1 || result.Effects[0].Argument != "pressed" {
		t.Fatalf("the queued key did not run: %+v", result)
	}
	if result.Manifest != nil || len(r.Manifest().Config.Keymaps) != len(m.Config.Keymaps)+1 {
		t.Fatalf("the queued key's old key table replaced the new one: %d mappings", len(r.Manifest().Config.Keymaps))
	}
}
