package plugin

import (
	"testing"
	"time"
)

// publicDeferredFixture installs real provider and command entry points for public continuation tests.
func publicDeferredFixture(t *testing.T) *Runtime {
	t.Helper()
	return openTestRuntime(t, `local handle
local cleanup_runs = 0
wraith.providers.register("deferred", {
	models = function() end,
	show = function() end,
	chat = function(ctx)
		local original = ctx.invocation.id
		ctx.data.array[1] = "mutated callback copy"
		handle = wraith.invocation.defer(original, function(next)
			assert(next.invocation.id == original)
			assert(next.invocation.name == "deferred" and next.invocation.method == "chat")
			assert(wraith.json.encode(next.data) == '{"array":[],"object":{},"value":null}')
			wraith.invocation.finish(original, { prompt = next.prompt })
		end, {
			cleanup = function(...)
				assert(select("#", ...) == 1)
				cleanup_runs = cleanup_runs + 1
				wraith.notify((...) .. ":" .. cleanup_runs .. ":" .. wraith.prompt.get())
			end,
		})
	end,
})
wraith.commands.create("resume", function()
	wraith.notify(tostring(wraith.invocation.resume(handle)))
end)
wraith.commands.create("cancel", function()
	wraith.notify(tostring(wraith.invocation.cancel_deferred(handle)))
end)
wraith.commands.create("receipt", function()
	wraith.notify(handle)
end)
wraith.commands.create("status", function()
	wraith.notify(tostring(cleanup_runs))
end)
wraith.commands.create("hold", function()
	wraith.commands.create("unrelated", function() end)
end)`)
}

// submitPublicInvocation waits for the real actor while leaving publication decisions to the caller.
func submitPublicInvocation(t *testing.T, r *Runtime, start InvocationStart, snapshot any) Result {
	t.Helper()
	pending, err := r.SubmitInvocation(start, snapshot, r.Manifest().Config)
	if err != nil {
		t.Fatal(err)
	}
	return receiveResult(t, pending)
}

// decidePublicDeferred checks and completes an actual registry publication barrier.
func decidePublicDeferred(t *testing.T, r *Runtime, result Result, accepted bool) {
	t.Helper()
	if result.Err != nil || result.Manifest == nil {
		t.Fatalf("deferred transition did not stage publication: %+v", result)
	}
	if err := r.Acknowledge(result.Revision, accepted); err != nil {
		t.Fatal(err)
	}
}

// receivePublicCleanup waits for idle delivery without submitting work that could wake the actor.
func receivePublicCleanup(t *testing.T, r *Runtime) InvocationStart {
	t.Helper()
	select {
	case notice := <-r.InvocationStarts():
		if notice.Delivery != InvocationCleanup {
			t.Fatalf("expected cleanup delivery, received %+v", notice)
		}
		return notice
	case <-time.After(3 * time.Second):
		t.Fatal("idle runtime did not deliver cleanup")
		return InvocationStart{}
	}
}
