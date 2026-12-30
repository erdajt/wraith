package ui

import (
	"context"
	"testing"
	"time"
)

// TestPublicDeferredResumeUsesOriginalRequestAndCurrentInput carries a real held request through UI scheduling and
// completion.
func TestPublicDeferredResumeUsesOriginalRequestAndCurrentInput(t *testing.T) {
	a := pluginFixture(t, `
local handle, original
local cleaned = false
wraith.providers.register("custom", {
	models = function() end,
	show = function() end,
	chat = function(ctx)
		original = ctx.invocation.id
		ctx.data.changed = "lua mutation"
		handle = wraith.invocation.defer(original, function(current)
			assert(current.invocation.id == original and current.data.changed == nil)
			assert(current.prompt == "fresh continuation input")
			wraith.prompt.set("resumed input")
			wraith.invocation.finish(original, { content = "done" })
		end, {
			cleanup = function()
				cleaned = true
			end,
		})
	end,
})
wraith.commands.create("continueheld", function()
	assert(wraith.invocation.resume(handle))
	assert(not wraith.invocation.resume(handle))
end)
wraith.commands.create("verify", function()
	assert(not cleaned and not wraith.invocation.resume(handle))
	wraith.notify("complete")
end)
`)
	call, start := uiInvocation(t, a)
	birth := awaitCleanupMessage(t, a.callPluginInvocation(start)).(pluginInvocationResultMsg)
	a.applyPluginResult(birth.Result)
	if birth.Result.Result.Err != nil || !a.plugins.InvocationValid(call.ID) {
		t.Fatalf("public defer failed: %+v", birth.Result.Result)
	}
	resume := awaitCleanupMessage(t, a.runCommand("continueheld")).(pluginResultMsg)
	next := a.applyPluginResult(resume)
	if resume.Result.Err != nil || next == nil {
		t.Fatalf("public resume failed: %+v", resume.Result)
	}
	a.Prompt.Set("fresh continuation input")
	scheduled := awaitCleanupMessage(t, next).(pluginScheduledMsg)
	continuation := awaitCleanupMessage(t, a.runPluginSchedule(scheduled)).(pluginResultMsg)
	if continuation.Result.Err != nil || continuation.Result.Invocation != call.ID {
		t.Fatalf("continuation lost its original authority: %+v", continuation.Result)
	}
	a.Update(continuation)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	final, err := call.Next(ctx)
	if err != nil || !final.Final || final.Error != "" || string(final.Data) != `{"content":"done"}` || a.Prompt.String() != "resumed input" {
		t.Fatalf("resumed UI request did not complete: %+v; %v; %s", final, err, a.notice)
	}
	a.Update(awaitCleanupMessage(t, a.runCommand("verify")))
	if a.notice != "complete" {
		t.Fatalf("consumed cleanup was treated as a finally callback: %s", a.notice)
	}
}
