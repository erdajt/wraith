package plugin

import (
	"encoding/json"
	"slices"
	"testing"
)

// ordinaryCallbacks return a completion-shaped table from every other callback role.
const ordinaryCallbacks = `
local items = { { text = "ignored", from = 7, to = 17 } }
wraith.providers.register("returning", {
	models = function() end,
	show = function() end,
	chat = function(ctx)
		return provider_script(ctx)
	end,
})
wraith.tools.register("returning_tool", {
	parameters = { type = "object" },
	run = function()
		tool_runs = (tool_runs or 0) + 1
		assert(wraith.invocation.resume(held_handle))
		return items
	end,
})
wraith.commands.create("returning", function()
	command_runs = (command_runs or 0) + 1
	wraith.schedule(function()
		schedule_runs = (schedule_runs or 0) + 1
		return items
	end)
	wraith.timer.start(1, function()
		resource_runs = (resource_runs or 0) + 1
		return items
	end)
	return items
end)
`

// beginExtension admits a provider or tool request and claims it without entering Lua.
func beginExtension(t *testing.T, e *engine, r *Runtime, binding InvocationBinding) (*Invocation, queuedRequest) {
	t.Helper()
	call, err := r.BeginInvocation(t.Context(), InvocationRequest{Binding: binding, Data: json.RawMessage(`{}`)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(call.Close)
	return call, claimCompletion(t, e, r, nil)
}

// returningProvider finds the scripted provider beside the fixture's own.
func returningProvider(t *testing.T, r *Runtime) InvocationBinding {
	t.Helper()
	for _, definition := range r.Manifest().Providers {
		if definition.Name == "returning" {
			return InvocationBinding{"provider", definition.Name, "chat", definition.Owner, definition.Lease, definition.Chat, definition.Revision}
		}
	}
	t.Fatal("fixture provider is absent")
	return InvocationBinding{}
}

// TestCompletionOrdinaryCallbacksIgnoreReturns collects a return only for a completion's own start.
func TestCompletionOrdinaryCallbacksIgnoreReturns(t *testing.T) {
	e, r, _ := completionActorFixture(t, countingCompleter, ordinaryCallbacks)
	ignored := func(role string, result Result, live ...*Invocation) {
		t.Helper()
		if result.Err != nil || len(completionReplies(result)) != 0 {
			t.Fatalf("%s callback's return was collected: %+v", role, result)
		}
		for _, call := range live {
			if !r.InvocationValid(call.ID) {
				t.Fatalf("%s callback's return settled its request", role)
			}
		}
	}

	command, _ := r.Manifest().LookupCommand("returning")
	reply, err := r.SubmitCommand(CommandCall{Binding: command.Binding, TypedName: "returning", Origin: "slash", SourceOrigin: "slash"}, map[string]any{}, e.manifest.Config, "")
	if err != nil {
		t.Fatal(err)
	}
	staged := invokeQueued(t, e, r, queuedRequest{request: <-r.queue, reply: reply})
	ignored("command", staged)
	if !slices.Equal(stagedNames(staged), []string{"schedule.callback", "resource.activate"}) || luaCount(e, "command_runs") != 1 {
		t.Fatalf("command did not stage its background work: %+v", staged)
	}
	ignored("schedule", invokeDeferredRequest(t, e, r, stagedArguments(staged, "schedule.callback")[0], "", nil))
	ignored("resource", deliverResource(t, e, r, stagedArguments(staged, "resource.activate")[0], nil))

	setLuaScript(t, e, "provider_script", `
provider_runs = (provider_runs or 0) + 1
held_handle = wraith.invocation.defer(ctx.invocation.id, function()
	continuation_runs = (continuation_runs or 0) + 1
	return { { text = "ignored", from = 7, to = 17 } }
end, {
	cleanup = function(reason)
		cleanup_reasons = (cleanup_reasons or "") .. reason .. ";"
		return { { text = "ignored", from = 7, to = 17 } }
	end,
})
return { { text = "ignored", from = 7, to = 17 } }`)
	provider, queued := beginExtension(t, e, r, returningProvider(t, r))
	held := invokeQueued(t, e, r, queued)
	ignored("provider", held, provider)
	if held.Manifest == nil {
		t.Fatalf("provider did not stage its hold: %+v", held)
	}
	publishDeferredResult(t, e, r, true, nil)
	acceptedHandle := luaText(e, "held_handle")

	definition := r.Manifest().Tools[0]
	tool, queued := beginExtension(t, e, r, InvocationBinding{"tool", definition.Name, "run", definition.Owner, definition.Lease, definition.Callback, definition.Revision})
	resumed := invokeQueued(t, e, r, queued)
	ignored("tool", resumed, tool, provider)
	if !slices.Equal(stagedArguments(resumed, "schedule.callback"), []string{acceptedHandle}) {
		t.Fatalf("tool did not stage the provider's receipt: %+v", resumed)
	}
	publishDeferredResult(t, e, r, true, nil)

	// a provider continuation returns the same table and is still an ordinary callback.
	// a hold is no outcome for a provider, so its request stays live until the host closes it.
	ignored("continuation", invokeDeferredRequest(t, e, r, acceptedHandle, tool.ID, nil), provider, tool)
	provider.Close()

	second, queued := beginExtension(t, e, r, returningProvider(t, r))
	ignored("provider", invokeQueued(t, e, r, queued), second)
	publishDeferredResult(t, e, r, true, nil)
	second.Close()
	ignored("cleanup", drainCompletionCleanup(t, e, r), tool)
	for name, want := range map[string]int{"provider_runs": 2, "tool_runs": 1, "schedule_runs": 1, "resource_runs": 1, "continuation_runs": 1} {
		if luaCount(e, name) != want {
			t.Fatalf("%s = %d, want %d", name, luaCount(e, name), want)
		}
	}
	if luaText(e, "cleanup_reasons") != "released;" {
		t.Fatalf("cleanup ran with the wrong reason: %q", luaText(e, "cleanup_reasons"))
	}
}

// TestCompletionOrdinaryProviderKeepsGenericReplies leaves streaming, object replies and input effects to providers.
func TestCompletionOrdinaryProviderKeepsGenericReplies(t *testing.T) {
	e, r, _ := completionActorFixture(t, countingCompleter, ordinaryCallbacks)
	setLuaScript(t, e, "provider_script", `
local reply, id = wraith.invocation, ctx.invocation.id
wraith.prompt.set("changed")
wraith.action("command.q")
reply.emit(id, { content = "partial" })
reply.finish(id, { answer = 42, nested = { true } })`)
	provider, queued := beginExtension(t, e, r, returningProvider(t, r))
	result := invokeQueued(t, e, r, queued)
	replies := completionReplies(result)
	if result.Err != nil || len(replies) != 2 || !slices.Equal(stagedNames(result), []string{"prompt.set", "command.q"}) {
		t.Fatalf("provider lost a generic reply or an ordinary effect: %+v", result)
	}
	if replies[0].Kind != "emit" || string(replies[0].Data) != `{"content":"partial"}` || replies[1].Kind != "finish" || string(replies[1].Data) != `{"answer":42,"nested":[true]}` {
		t.Fatalf("provider replies left the generic codec: %s, %s", replies[0].Data, replies[1].Data)
	}
	commitCompletionReplies(t, r, result)
	if r.InvocationValid(provider.ID) {
		t.Fatal("committed provider finish left its request live")
	}
}
