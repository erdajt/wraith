package plugin

import "testing"

// TestPublicCleanupResourceFollowsCreatorLifetime activates a real worker after original authority is gone.
func TestPublicCleanupResourceFollowsCreatorLifetime(t *testing.T) {
	r := openTestRuntime(t, `package.preload.owned = function()
	local timer
	return {
		setup = function()
			wraith.providers.register("deferred", {
				models = function() end,
				show = function() end,
				chat = function(ctx)
					wraith.invocation.defer(ctx.invocation.id, function() end, {
						cleanup = function()
							timer = wraith.timer.start(60000, function()
								error("unexpected timer delivery")
							end)
						end,
					})
				end,
			})
			wraith.commands.create("status", function()
				assert(wraith.resource.status(timer).state == "running")
				wraith.notify("live worker")
			end)
		end,
	}
end
wraith.plugins.load("owned")
wraith.commands.create("retire", function()
	wraith.plugins.unload("owned")
end)`)
	original, start := beginTestInvocation(t, r, `{}`)
	decidePublicDeferred(t, r, submitPublicInvocation(t, r, start, nil), true)
	original.Close()
	notice := receivePublicCleanup(t, r)
	result := submitPublicInvocation(t, r, notice, nil)
	if result.Err != nil || result.Invocation != "" || len(result.Effects) != 1 || result.Effects[0].Name != "resource.activate" || result.Effects[0].Invocation != "" {
		t.Fatalf("cleanup did not reserve an independent managed worker: %+v", result)
	}
	resource := result.Effects[0]
	if err := r.Activate([]string{resource.Argument}); err != nil {
		t.Fatal(err)
	}
	original.Close()
	status := submitManagerCommand(t, r, "status", "")
	if status.Err != nil || len(status.Effects) != 1 || status.Effects[0].Argument != "live worker" {
		t.Fatalf("original request release canceled cleanup-owned worker: %+v", status)
	}

	decidePublicDeferred(t, r, submitManagerCommand(t, r, "retire", ""), true)
	if _, err := r.services.Status(resource.Argument, resource.Owner); err == nil {
		t.Fatal("accepted creator retirement retained its cleanup worker")
	}
}
