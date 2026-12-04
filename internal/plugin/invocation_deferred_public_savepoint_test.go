package plugin

import (
	"fmt"
	"strings"
	"testing"
)

// TestPublicDeferredNestedConflictPreservesEarlierWork validates actual package savepoints through installed APIs.
func TestPublicDeferredNestedConflictPreservesEarlierWork(t *testing.T) {
	for _, setup := range []bool{false, true} {
		for _, terminalFirst := range []bool{false, true} {
			t.Run(fmt.Sprintf("setup=%t/terminal-first=%t", setup, terminalFirst), func(t *testing.T) {
				r := openTestRuntime(t, `local handle
wraith.providers.register("deferred", {
	models = function() end,
	show = function() end,
	chat = function(ctx)
		local function conflict()
			if ctx.data.terminal_first then
				wraith.invocation.defer(ctx.invocation.id, function() end)
			else
				wraith.invocation.finish(ctx.invocation.id, {})
			end
			wraith.notify("discarded")
		end
		package.preload.nested = function()
			return {
				setup = ctx.data.setup and conflict or function() end,
				run = conflict,
			}
		end
		if not ctx.data.setup then
			wraith.plugins.load("nested")
		end
		wraith.notify("before")
		if ctx.data.terminal_first then
			wraith.invocation.finish(ctx.invocation.id, {})
		else
			handle = wraith.invocation.defer(ctx.invocation.id, function()
				wraith.notify("retained continuation")
			end)
		end
		local ok, err = pcall(function()
			if ctx.data.setup then
				wraith.plugins.load("nested")
			else
				wraith.plugins.call("nested", "run")
			end
		end)
		assert(not ok and tostring(err):find("conflicts", 1, true))
		assert((wraith.plugins.state("nested") == nil) == ctx.data.setup)
		wraith.notify("after")
	end,
})
wraith.commands.create("resume", function()
	assert(wraith.invocation.resume(handle))
end)`)
				original, start := beginTestInvocation(t, r, fmt.Sprintf(`{"setup":%t,"terminal_first":%t}`, setup, terminalFirst))
				result := submitPublicInvocation(t, r, start, nil)
				if result.Err != nil || !r.InvocationValid(original.ID) {
					t.Fatalf("caught nested conflict escaped its savepoint: %+v", result)
				}
				if result.Manifest != nil {
					decidePublicDeferred(t, r, result, true)
				}
				var notices []string
				var replies []InvocationEffect
				for _, effect := range result.Effects {
					if effect.Name == "notify" {
						notices = append(notices, effect.Argument)
					} else if effect.Name == "invocation.reply" {
						replies = append(replies, effect.Data.(InvocationEffect))
					}
				}
				if strings.Join(notices, ",") != "before,after" || len(replies) != map[bool]int{false: 0, true: 1}[terminalFirst] {
					t.Fatalf("nested failure changed earlier effects: %+v", result)
				}
				if terminalFirst {
					if err := r.CommitInvocation(replies[0]); err != nil || r.InvocationValid(original.ID) {
						t.Fatalf("preserved terminal reply failed: %v", err)
					}
					return
				}

				resumed := submitManagerCommand(t, r, "resume", "")
				decidePublicDeferred(t, r, resumed, true)
				if len(resumed.Effects) != 1 || resumed.Effects[0].Name != "schedule.callback" {
					t.Fatalf("original hold did not survive nested rollback: %+v", resumed)
				}
				pending, err := r.Submit(resumed.Effects[0].Argument, "", nil, r.Manifest().Config)
				if err != nil {
					t.Fatal(err)
				}
				completed := receiveResult(t, pending)
				if completed.Err != nil || len(completed.Effects) != 1 || completed.Effects[0].Argument != "retained continuation" || !r.InvocationValid(original.ID) {
					t.Fatalf("nested rollback lost earlier continuation authority: %+v", completed)
				}
			})
		}
	}
}
