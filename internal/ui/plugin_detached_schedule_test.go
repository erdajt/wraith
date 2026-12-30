package ui

import (
	"context"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// TestDetachedScheduleUsesFreshWorkspaceAfterParentCancellation preserves accepted work without inheriting its
// producer.
func TestDetachedScheduleUsesFreshWorkspaceAfterParentCancellation(t *testing.T) {
	a := pluginFixture(t, `
wraith.providers.register("custom", {
	models = function() end,
	show = function() end,
	chat = function(ctx)
		local parent = ctx.invocation.id
		wraith.schedule(function()
			error("inherited callback survived parent cancellation")
		end)
		wraith.schedule(function(current)
			assert(current.invocation == nil and current.data == nil)
			assert(current.prompt == "fresh workspace")
			assert(not pcall(wraith.invocation.finish, parent, {}))
			wraith.prompt.set("detached result")
			wraith.notify("complete")
		end, { detached = true })
		wraith.prompt.set("accepted producer")
	end,
})
`)
	call, start := uiInvocation(t, a)
	result := a.callPluginInvocation(start)().(pluginInvocationResultMsg).Result
	next := a.applyPluginResult(result)
	if next == nil || a.Prompt.String() != "accepted producer" {
		t.Fatalf("producer effects were not accepted: %s", a.notice)
	}
	scheduled, ok := next().(pluginScheduledMsg)
	if !ok || len(scheduled.IDs) != 2 {
		t.Fatal("accepted producer did not queue both scheduled siblings")
	}
	a.plugins.AbortInvocation(call.ID, context.Canceled)
	a.Prompt.Set("fresh workspace")
	runScheduledProgram(t, a, func() tea.Msg { return scheduled })
	if a.Prompt.String() != "detached result" || a.pluginInvocation != "" || len(a.inputHistory) != 0 {
		t.Fatalf("detached UI work retained producer context: %q; %s; %v", a.Prompt.String(), a.pluginInvocation, a.inputHistory)
	}
}

// TestDetachedScheduleStillRejectsStaleResult keeps accepted work subject to ordinary input ownership.
func TestDetachedScheduleStillRejectsStaleResult(t *testing.T) {
	a := pluginFixture(t, `
wraith.providers.register("custom", {
	models = function() end,
	show = function() end,
	chat = function()
		wraith.schedule(function(ctx)
			assert(ctx.invocation == nil and ctx.prompt == "current draft")
			wraith.prompt.set("stale replacement")
		end, { detached = true })
	end,
})
`)
	call, start := uiInvocation(t, a)
	result := a.callPluginInvocation(start)().(pluginInvocationResultMsg).Result
	next := a.applyPluginResult(result)
	if next == nil {
		t.Fatalf("detached schedule was not accepted: %s", a.notice)
	}
	scheduled := next().(pluginScheduledMsg)
	a.plugins.AbortInvocation(call.ID, context.Canceled)
	a.Prompt.Set("current draft")
	callback := a.runPluginSchedule(scheduled)
	if callback == nil {
		t.Fatalf("accepted detached work did not dispatch: %s", a.notice)
	}
	message := callback().(pluginResultMsg)
	if message.Invocation != "" || message.Result.Invocation != "" || message.Result.Err != nil || len(message.Result.Effects) != 1 {
		t.Fatalf("detached UI envelope inherited invocation state: %+v", message)
	}
	a.Prompt.Set("newer draft")
	a.Update(message)
	if a.Prompt.String() != "newer draft" {
		t.Fatal("detached callback bypassed stale input protection")
	}
}

// TestDetachedScheduleBirthRequiresAcceptedProducer discards schedules when their producing effect chain is refused.
func TestDetachedScheduleBirthRequiresAcceptedProducer(t *testing.T) {
	for _, refusal := range []string{"canceled invocation", "changed input"} {
		t.Run(refusal, func(t *testing.T) {
			a := pluginFixture(t, `
local function produce()
	wraith.schedule(function()
		error("unaccepted detached work ran")
	end, { detached = true })
	wraith.prompt.set("unaccepted producer")
end
wraith.providers.register("custom", {
	models = function() end,
	show = function() end,
	chat = produce,
})
wraith.commands.create("produce", produce)
`)
			var result pluginResultMsg
			if refusal == "canceled invocation" {
				call, start := uiInvocation(t, a)
				result = a.callPluginInvocation(start)().(pluginInvocationResultMsg).Result
				a.plugins.AbortInvocation(call.ID, context.Canceled)
			} else {
				result = a.runCommand("produce")().(pluginResultMsg)
				a.Prompt.Set("new input")
			}
			if result.Result.Err != nil || len(result.Result.Effects) != 2 || result.Result.Effects[0].Name != "schedule.callback" {
				t.Fatalf("producer did not emit ordered effects: %+v", result.Result)
			}
			id := result.Result.Effects[0].Argument
			before := a.Prompt.String()
			if next := a.applyPluginResult(result); next != nil || a.Prompt.String() != before {
				t.Fatal("refused producer applied effects or dispatched work")
			}
			pending, err := a.plugins.Submit(id, "", nil, a.Config)
			if err != nil {
				t.Fatal(err)
			}
			select {
			case skipped := <-pending:
				if skipped.Err != nil || len(skipped.Effects) != 0 {
					t.Fatalf("refused birth retained executable work: %+v", skipped)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("discarded schedule did not settle")
			}
		})
	}
}

// TestDetachedScheduleKeepsManagedBackgroundPolicy accepts scheduling without overwriting a changed prompt.
func TestDetachedScheduleKeepsManagedBackgroundPolicy(t *testing.T) {
	a := pluginFixture(t, `
wraith.providers.register("custom", {
	models = function() end,
	show = function() end,
	chat = function()
		wraith.schedule(function(ctx)
			assert(ctx.invocation == nil and ctx.prompt == "new input")
			wraith.notify("complete")
		end, { detached = true })
		wraith.prompt.set("old request input")
	end,
})
`)
	call, start := uiInvocation(t, a)
	result := a.callPluginInvocation(start)().(pluginInvocationResultMsg).Result
	a.Prompt.Set("new input")
	next := a.applyPluginResult(result)
	if next == nil || a.Prompt.String() != "new input" {
		t.Fatalf("managed background policy changed: %q; %s", a.Prompt.String(), a.notice)
	}
	a.plugins.AbortInvocation(call.ID, context.Canceled)
	runScheduledProgram(t, a, next)
	if a.Prompt.String() != "new input" {
		t.Fatal("detached managed work overwrote newer input")
	}
}
