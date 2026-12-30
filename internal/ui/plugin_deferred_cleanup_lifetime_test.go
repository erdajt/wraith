package ui

import (
	"context"
	"strings"
	"testing"
)

// TestPublicCleanupConsumptionSurvivesFailure never retries a callback after error or rejected registration.
func TestPublicCleanupConsumptionSurvivesFailure(t *testing.T) {
	for _, rejected := range []bool{false, true} {
		t.Run(map[bool]string{false: "callback error", true: "rejected registration"}[rejected], func(t *testing.T) {
			body := `error("cleanup failed once")`
			if rejected {
				body = `wraith.commands.create("unaccepted", function() end)`
			}
			a, call := publicCleanupFixture(t, body)
			a.plugins.AbortInvocation(call.ID, context.Canceled)
			notice := publicCleanupNotice(t, a)
			result := awaitCleanupMessage(t, a.callPluginInvocation(notice)).(pluginInvocationResultMsg)
			if rejected {
				if result.Result.Result.Err != nil || result.Result.Result.Manifest == nil {
					t.Fatalf("cleanup registration did not reach host acceptance: %+v", result.Result.Result)
				}
				a.Prompt.Set("new input")
			} else if result.Result.Result.Err == nil || !strings.Contains(result.Result.Result.Err.Error(), "cleanup failed once") {
				t.Fatal("cleanup error was not reported")
			}
			_, watcher := a.Update(result)
			runCleanupWatcherProbe(t, a, watcher)
			if _, ok := a.pluginManifest.LookupCommand("unaccepted"); ok {
				t.Fatal("rejected cleanup registration became visible")
			}
			duplicate := awaitCleanupMessage(t, a.callPluginInvocation(notice)).(pluginInvocationResultMsg)
			if duplicate.Result.Result.Err != nil || len(duplicate.Result.Result.Effects) != 0 || duplicate.Result.Result.Manifest != nil {
				t.Fatal("consumed cleanup retried after a failed outcome")
			}
			a.notice = ""
			a.Update(awaitCleanupMessage(t, a.runCommand("verify 1")))
			if a.notice != "complete" {
				t.Fatalf("failed cleanup consumption was rolled back: %s", a.notice)
			}
		})
	}
}

// TestPublicCleanupCannotOutliveItsCreator checks pending delivery and already returned effects against real owner
// retirement.
func TestPublicCleanupCannotOutliveItsCreator(t *testing.T) {
	for _, delivered := range []bool{false, true} {
		t.Run(map[bool]string{false: "pending notice", true: "returned effects"}[delivered], func(t *testing.T) {
			a := pluginFixture(t, `
package.preload.owned = function()
	return {
		setup = function()
			wraith.providers.register("custom", {
				models = function() end,
				show = function() end,
				chat = function(ctx)
					wraith.invocation.defer(ctx.invocation.id, function() end, {
						cleanup = function()
							wraith.prompt.set("retired owner input")
						end,
					})
				end,
			})
		end,
	}
end
wraith.plugins.load("owned")
wraith.commands.create("removeowned", function()
	wraith.plugins.unload("owned")
end)
`)
			call, start := uiInvocation(t, a)
			birth := awaitCleanupMessage(t, a.callPluginInvocation(start)).(pluginInvocationResultMsg)
			a.applyPluginResult(birth.Result)
			if birth.Result.Result.Err != nil || !a.plugins.InvocationValid(call.ID) {
				t.Fatalf("owned public defer failed: %+v", birth.Result.Result)
			}
			a.plugins.AbortInvocation(call.ID, context.Canceled)
			notice := publicCleanupNotice(t, a)
			var result pluginInvocationResultMsg
			if delivered {
				result = awaitCleanupMessage(t, a.callPluginInvocation(notice)).(pluginInvocationResultMsg)
				if result.Result.Result.Err != nil || len(result.Result.Result.Effects) != 1 {
					t.Fatalf("live creator did not produce cleanup: %+v", result.Result.Result)
				}
			}
			a.Update(awaitCleanupMessage(t, a.runCommand("removeowned")))
			if _, ok := a.plugins.Manifest().LookupCommand("removeowned"); !ok || len(a.plugins.Manifest().Providers) != 0 {
				t.Fatal("creator retirement did not publish")
			}
			if !delivered {
				result = awaitCleanupMessage(t, a.callPluginInvocation(notice)).(pluginInvocationResultMsg)
				if result.Result.Result.Err != nil || len(result.Result.Result.Effects) != 0 {
					t.Fatal("retired creator entered pending cleanup")
				}
			}
			a.Update(result)
			if a.Prompt.String() == "retired owner input" {
				t.Fatal("cleanup bypassed creator lifetime validation")
			}
		})
	}
}
