package plugin

import (
	"fmt"
	"strings"
	"testing"
)

// TestPublicDeferredTerminalConflictRejectsTheWholeCallback reaches validation through each installed transition in
// both orders.
func TestPublicDeferredTerminalConflictRejectsTheWholeCallback(t *testing.T) {
	for _, operation := range []string{"defer", "resume", "cancel_deferred"} {
		for _, first := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/terminal-first=%t", operation, first), func(t *testing.T) {
				r := openTestRuntime(t, `local handle
wraith.providers.register("deferred", {
	models = function() end,
	show = function() end,
	chat = function(ctx)
		if ctx.data.capture then
			handle = wraith.invocation.defer(ctx.invocation.id, function() end)
		end
	end,
})
wraith.commands.create("conflict", function(ctx)
	local function transition()
		if ctx.operation == "defer" then
			handle = wraith.invocation.defer(ctx.invocation.id, function() end)
		else
			assert(wraith.invocation[ctx.operation](handle))
		end
	end
	if ctx.terminal_first then
		wraith.invocation.finish(ctx.invocation.id, {})
		transition()
	else
		transition()
		wraith.invocation.finish(ctx.invocation.id, {})
	end
end)`)
				original, start := beginTestInvocation(t, r, fmt.Sprintf(`{"capture":%t}`, operation != "defer"))
				birth := submitPublicInvocation(t, r, start, nil)
				if operation != "defer" {
					decidePublicDeferred(t, r, birth, true)
				} else if birth.Err != nil {
					t.Fatal(birth.Err)
				}
				entry, ok := r.Manifest().LookupCommand("conflict")
				if !ok {
					t.Fatal("conflict command missing")
				}
				pending, err := r.SubmitWithinInvocation(original.ID, entry.Binding.Callback, "", map[string]any{"operation": operation, "terminal_first": first}, r.Manifest().Config)
				if err != nil {
					t.Fatal(err)
				}
				result := receiveResult(t, pending)
				if result.Err == nil || !strings.Contains(result.Err.Error(), "conflicts") || result.Manifest != nil || len(result.Effects) != 0 || r.InvocationValid(original.ID) {
					t.Fatalf("conflicting public transaction escaped validation: %+v", result)
				}
			})
		}
	}
}

// TestPublicDeferredCancelRemovesSameTransactionResume accepts cleanup debt while removing every runnable receipt for
// that hold.
func TestPublicDeferredCancelRemovesSameTransactionResume(t *testing.T) {
	for _, resume := range []bool{false, true} {
		t.Run(map[bool]string{false: "capture then cancel", true: "capture resume cancel"}[resume], func(t *testing.T) {
			r := openTestRuntime(t, `wraith.providers.register("deferred", {
	models = function() end,
	show = function() end,
	chat = function(ctx)
		local handle = wraith.invocation.defer(ctx.invocation.id, function()
			error("canceled continuation ran")
		end, {
			cleanup = function(reason)
				assert(reason == "canceled")
				wraith.notify("cleaned")
			end,
		})
		if ctx.data.resume then
			assert(wraith.invocation.resume(handle))
		end
		assert(wraith.invocation.cancel_deferred(handle))
		assert(not wraith.invocation.resume(handle))
		assert(not wraith.invocation.cancel_deferred(handle))
	end,
})`)
			original, start := beginTestInvocation(t, r, fmt.Sprintf(`{"resume":%t}`, resume))
			birth := submitPublicInvocation(t, r, start, nil)
			if !r.InvocationValid(original.ID) || len(birth.Effects) != 0 {
				t.Fatalf("unaccepted cancel settled or retained a runnable receipt: %+v", birth)
			}
			decidePublicDeferred(t, r, birth, true)
			notice := receivePublicCleanup(t, r)
			result := submitPublicInvocation(t, r, notice, nil)
			if result.Err != nil || len(result.Effects) != 1 || result.Effects[0].Argument != "cleaned" || r.InvocationValid(original.ID) {
				t.Fatalf("accepted cancel lost its cleanup obligation: %+v", result)
			}
		})
	}
}
