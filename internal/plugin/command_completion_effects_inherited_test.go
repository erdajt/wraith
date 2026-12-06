package plugin

import (
	"slices"
	"strings"
	"testing"
)

// effectAttempts tries one call from each forbidden family, counts the refusals and then stages a notice.
const effectAttempts = `
local refused = 0
for _, attempt in ipairs({
	function()
		wraith.action("command.q")
	end,
	function()
		wraith.prompt.set("changed")
	end,
	function()
		wraith.input.feed("x")
	end,
	function()
		wraith.windows.focus(1)
	end,
	function()
		wraith.commands.run("ordinary")
	end,
}) do
	local ok, message = pcall(attempt)
	if not ok and tostring(message):find("command completion cannot run actions or change input", 1, true) then
		refused = refused + 1
	end
end
attempts_refused = refused
wraith.notify("attempted")
`

// inheritingScript holds the request and schedules one callback that inherits it without a typed start.
const inheritingScript = `
wraith.schedule(function(next)
	return inherited_script(next)
end)
held_handle = wraith.invocation.defer(ctx.invocation.id, function()
	continuation_runs = (continuation_runs or 0) + 1
	return { { text = "resumed", from = 7, to = 17 } }
end, {
	cleanup = function(reason)
		cleanup_reasons = (cleanup_reasons or "") .. reason .. ";"
	end,
})
`

// TestCompletionEffectsBindInheritedCallbacks follows the request into scheduled and resource callbacks.
// a detached callback has no ambient request, so the same calls stage their effects there.
func TestCompletionEffectsBindInheritedCallbacks(t *testing.T) {
	e, r, request := completionActorFixture(t, scriptedCompleter, "")
	setLuaScript(t, e, "inherited_script", effectAttempts)
	call, result := runCompletionScript(t, e, r, request, inheritingScript+`
wraith.schedule(function(next)
	return inherited_script(next)
end, { detached = true })
wraith.timer.start(1, function(next)
	return inherited_script(next)
end)`)
	receipts, resources := stagedArguments(result, "schedule.callback"), stagedArguments(result, "resource.activate")
	if result.Err != nil || result.Manifest == nil || len(receipts) != 2 || len(resources) != 1 {
		t.Fatalf("completer did not hold its request beside background work: %+v", result)
	}
	publishDeferredResult(t, e, r, true, nil)

	for _, test := range []struct {
		name    string
		deliver func() Result
	}{
		{"schedule", func() Result { return invokeDeferredRequest(t, e, r, receipts[0], call.ID, nil) }},
		{"resource", func() Result { return deliverResource(t, e, r, resources[0], nil) }},
	} {
		delivered := test.deliver()
		if delivered.Err != nil || delivered.Invocation != call.ID || luaCount(e, "attempts_refused") != 5 || !slices.Equal(stagedNames(delivered), []string{"notify"}) {
			t.Fatalf("inherited %s callback was not held to the completion's effects: %+v", test.name, delivered)
		}
		if len(completionReplies(delivered)) != 0 || !r.InvocationValid(call.ID) {
			t.Fatalf("refused effects in the %s callback settled the request", test.name)
		}
	}

	detached := invokeDeferredRequest(t, e, r, receipts[1], call.ID, nil)
	if detached.Err != nil || detached.Invocation != "" || luaCount(e, "attempts_refused") != 0 {
		t.Fatalf("detached callback inherited the completion: %+v", detached)
	}
	if !slices.Equal(stagedNames(detached), []string{"command.q", "prompt.set", "input.feed", "window.focus_id", "command.execute", "notify"}) || !r.InvocationValid(call.ID) {
		t.Fatalf("detached callback lost an ordinary effect: %v", stagedNames(detached))
	}
}

// TestCompletionEffectsInheritedRepliesSettleTheRequest lets an inherited callback answer or resume the held request.
func TestCompletionEffectsInheritedRepliesSettleTheRequest(t *testing.T) {
	const conflict = "terminal invocation reply conflicts with a deferred transition"
	for _, test := range []struct{ name, script, cleanup string }{
		{"finish", "wraith.invocation.finish(ctx.invocation.id, { { text = \"later\", from = 7, to = 17 } })\nreturn \"ignored\"", "completed;"},
		{"fail", "assert(not pcall(wraith.invocation.defer, ctx.invocation.id, function() end))\nwraith.invocation.fail(ctx.invocation.id, \"probe\")", "failed;"},
		{"resume", `assert(wraith.invocation.resume(held_handle))`, ""},
		{"resume and finish", "assert(wraith.invocation.resume(held_handle))\nwraith.invocation.finish(ctx.invocation.id, {})", "failed;"},
	} {
		t.Run(test.name, func(t *testing.T) {
			e, r, request := completionActorFixture(t, scriptedCompleter, "")
			setLuaScript(t, e, "inherited_script", test.script)
			call, result := runCompletionScript(t, e, r, request, inheritingScript)
			receipts := stagedArguments(result, "schedule.callback")
			if result.Err != nil || result.Manifest == nil || len(receipts) != 1 {
				t.Fatalf("completer did not hold its request and schedule a callback: %+v", result)
			}
			publishDeferredResult(t, e, r, true, nil)
			handle := luaText(e, "held_handle")

			inherited := invokeDeferredRequest(t, e, r, receipts[0], call.ID, nil)
			if inherited.Invocation != call.ID {
				t.Fatalf("scheduled callback did not inherit its request: %+v", inherited)
			}
			switch test.name {
			case "finish":
				requireCompletionItems(t, r, call, inherited, request.Completion.Query, []CompletionItem{{Text: "later", From: 7, To: 17}})
			case "fail":
				requireCompletionProbe(t, r, call, inherited)
			case "resume":
				if inherited.Err != nil || inherited.Manifest == nil || !slices.Equal(stagedArguments(inherited, "schedule.callback"), []string{handle}) {
					t.Fatalf("inherited callback did not stage the resume receipt: %+v", inherited)
				}
				publishDeferredResult(t, e, r, true, nil)
				resumed := invokeDeferredRequest(t, e, r, handle, call.ID, nil)
				requireCompletionItems(t, r, call, resumed, request.Completion.Query, []CompletionItem{{Text: "resumed", From: 7, To: 17}})
			case "resume and finish":
				requireCompletionFailure(t, call, inherited, conflict)
				if e.scheduled[handle].deferred.phase != deferredHeld || e.rollback != nil {
					t.Fatal("rejected transaction did not restore the accepted hold")
				}
			}

			// a hold the reply left behind is owed its cleanup; a consumed continuation is owed nothing.
			if test.cleanup != "" {
				drainCompletionCleanup(t, e, r)
			}
			r.discardScheduled(e)
			e.maintainDeferred()
			if luaText(e, "cleanup_reasons") != test.cleanup || len(e.scheduled) != 0 || (luaCount(e, "continuation_runs") == 1) != (test.name == "resume") {
				t.Fatalf("settled request left the wrong debt: %q, %d slots", luaText(e, "cleanup_reasons"), len(e.scheduled))
			}
		})
	}
}

// TestCompletionEffectsIsolateInheritedListeners fails only the listener that reaches for a forbidden effect.
func TestCompletionEffectsIsolateInheritedListeners(t *testing.T) {
	e, r, request := completionActorFixture(t, countingCompleter, `
wraith.events.on("test.completion", function()
	listener_runs = (listener_runs or 0) + 1
	wraith.prompt.set("changed")
end)
wraith.events.on("test.completion", function()
	wraith.notify("observed")
end)
`)
	call, err := r.BeginInvocation(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	defer call.Close()
	deliver := func(invocation string) Result {
		t.Helper()
		reply, err := r.SubmitEvent("test.completion", e.events["test.completion"], nil, e.manifest.Config, invocation)
		if err != nil {
			t.Fatal(err)
		}
		return invokeQueued(t, e, r, queuedRequest{request: <-r.queue, reply: reply})
	}

	result := deliver(call.ID)
	if result.Err != nil || result.Invocation != call.ID || !slices.Equal(stagedNames(result), []string{"notify"}) || !r.InvocationValid(call.ID) {
		t.Fatalf("refused listener failed its event or the request: %+v", result)
	}
	if len(e.observerErrors) != 1 || !strings.Contains(e.observerErrors[0].Error(), completionForbidden) {
		t.Fatalf("listener was not refused in isolation: %v", e.observerErrors)
	}

	result = deliver("")
	if result.Err != nil || len(e.observerErrors) != 0 || !slices.Equal(stagedNames(result), []string{"prompt.set", "notify"}) || luaCount(e, "listener_runs") != 2 {
		t.Fatalf("listener outside a completion lost its effect: %+v", result)
	}
	result = invokeQueued(t, e, r, claimCompletion(t, e, r, nil))
	requireCompletionProbe(t, r, call, result)
}
