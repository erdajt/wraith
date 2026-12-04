package ui

import (
	"fmt"
	"testing"

	"github.com/erdajt/wraith/internal/plugin"
)

// publicCleanupFixture accepts a real deferred request while keeping cleanup observable through Lua commands.
func publicCleanupFixture(t *testing.T, body string) (*App, *plugin.Invocation) {
	t.Helper()
	a := pluginFixture(t, fmt.Sprintf(`
local requests, cleaned = 0, 0
local handle
wraith.providers.register("custom", {
	models = function() end,
	show = function() end,
	chat = function(ctx)
		requests = requests + 1
		if requests > 1 then
			wraith.notify("complete")
			return
		end
		handle = wraith.invocation.defer(ctx.invocation.id, function()
			error("unexpected continuation")
		end, {
			cleanup = function(...)
				assert(select("#", ...) == 1)
				local reason = ...
				assert(reason == "canceled" or reason == "released" or reason == "failed")
				assert(not pcall(wraith.invocation.finish, ctx.invocation.id, {}))
				cleaned = cleaned + 1
				assert(cleaned == 1)
				%s
			end,
		})
	end,
})
wraith.commands.create("verify", function(ctx)
	assert(cleaned == tonumber(ctx.argument))
	wraith.notify("complete")
end, "", { arguments = true })
wraith.commands.create("continueheld", function()
	assert(wraith.invocation.resume(handle))
end)
wraith.commands.create("hold", function()
	wraith.commands.create("temporary", function() end)
end)
`, body))
	call, start := uiInvocation(t, a)
	message := awaitCleanupMessage(t, a.callPluginInvocation(start)).(pluginInvocationResultMsg)
	if message.Result.Result.Err != nil || message.Result.Result.Manifest == nil {
		t.Fatalf("public defer did not stage its reservation: %+v", message.Result.Result)
	}
	if next := a.applyPluginResult(message.Result); next != nil || !a.plugins.InvocationValid(call.ID) {
		t.Fatalf("public defer was not accepted as pending work: %s", a.notice)
	}
	return a, call
}

// publicCleanupNotice waits for native idle maintenance rather than submitting work to wake it.
func publicCleanupNotice(t *testing.T, a *App) pluginInvocationMsg {
	t.Helper()
	notice, ok := awaitCleanupMessage(t, a.watchPluginInvocations(a.plugins)).(pluginInvocationMsg)
	if !ok || notice.Start.Delivery != plugin.InvocationCleanup {
		t.Fatalf("idle settlement did not deliver typed cleanup: %+v", notice)
	}
	return notice
}
