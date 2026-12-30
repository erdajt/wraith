package plugin

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

// TestPublicDeferredResumeCannotReviveCanceledNativeWork settles original authority while the actual resume publication
// is pending.
func TestPublicDeferredResumeCannotReviveCanceledNativeWork(t *testing.T) {
	for _, accepted := range []bool{false, true} {
		t.Run(map[bool]string{false: "rejected", true: "accepted"}[accepted], func(t *testing.T) {
			r := publicDeferredFixture(t)
			original, start := beginTestInvocation(t, r, `{"array":[],"object":{},"value":null}`)
			decidePublicDeferred(t, r, submitPublicInvocation(t, r, start, nil), true)
			resume := submitManagerCommand(t, r, "resume", "")
			r.AbortInvocation(original.ID, context.Canceled)
			decidePublicDeferred(t, r, resume, accepted)

			notice := receivePublicCleanup(t, r)
			result := submitPublicInvocation(t, r, notice, map[string]any{"prompt": "canceled resume"})
			if result.Err != nil || len(result.Effects) != 1 || result.Effects[0].Argument != "canceled:1:canceled resume" || r.InvocationValid(original.ID) {
				t.Fatalf("resume publication changed native cancellation or lost cleanup: %+v", result)
			}
		})
	}
}

// TestPublicModelToolDefersAndResumesWithOriginalArguments exercises the tool binding rather than a provider-only
// substitute.
func TestPublicModelToolDefersAndResumesWithOriginalArguments(t *testing.T) {
	r := openTestRuntime(t, `local handle
wraith.tools.register("deferred_tool", {
	parameters = { type = "object" },
	run = function(ctx)
		local original = ctx.invocation.id
		ctx.data.arguments.path = "mutated"
		handle = wraith.invocation.defer(original, function(next)
			assert(next.invocation.kind == "tool" and next.invocation.method == "run")
			assert(next.invocation.name == "deferred_tool" and next.invocation.id == original)
			assert(next.data.arguments.path == "original" and next.prompt == "current")
			assert(next.data.job_id == "test-job" and next.data.directory == "/workspace")
			wraith.invocation.finish(original, { result = next.data.arguments.path })
		end)
	end,
})
wraith.commands.create("resume", function()
	assert(wraith.invocation.resume(handle))
end)`)
	definition := r.Manifest().Tools[0]
	call, err := r.BeginInvocation(t.Context(), InvocationRequest{
		Binding: InvocationBinding{"tool", definition.Name, "run", definition.Owner, definition.Lease, definition.Callback, definition.Revision},
		Data:    json.RawMessage(`{"arguments":{"path":"original"},"job_id":"test-job","directory":"/workspace"}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(call.Close)
	var start InvocationStart
	select {
	case start = <-r.InvocationStarts():
	case <-time.After(3 * time.Second):
		t.Fatal("model tool start did not arrive")
	}
	decidePublicDeferred(t, r, submitPublicInvocation(t, r, start, nil), true)
	resume := submitManagerCommand(t, r, "resume", "")
	decidePublicDeferred(t, r, resume, true)
	if len(resume.Effects) != 1 || resume.Effects[0].Name != "schedule.callback" {
		t.Fatalf("model tool lost its continuation receipt: %+v", resume)
	}
	pending, err := r.Submit(resume.Effects[0].Argument, "", map[string]any{"prompt": "current"}, r.Manifest().Config)
	if err != nil {
		t.Fatal(err)
	}
	result := receiveResult(t, pending)
	if result.Err != nil || result.Invocation != call.ID || len(result.Effects) != 1 {
		t.Fatalf("model tool did not resume: %+v", result)
	}
	if err := r.CommitInvocation(result.Effects[0].Data.(InvocationEffect)); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	final, err := call.Next(ctx)
	if err != nil || !final.Final || final.Error != "" || string(final.Data) != `{"result":"original"}` {
		t.Fatalf("model tool completion: %+v, %v", final, err)
	}
}
