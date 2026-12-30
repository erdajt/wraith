package plugin

import (
	"slices"
	"strings"
	"testing"
)

const managerStartupController = `
local startup = require("wraith.manager.startup")
local missing, running, operation, completion = true, false, nil, nil
local starts, init_runs, fail_start = 0, 0, false
package.preload.startup_init = function()
	return {
		setup = function()
			init_runs = init_runs + 1
			wraith.commands.create("initialized", function() end)
		end,
	}
end
local store = {
	status = function()
		return operation
	end,
	inspect = function()
		return {}, {}
	end,
	missing = function()
		return missing and { "app" } or {}
	end,
	busy = function()
		return running
	end,
	plan_missing = function()
		return "plan"
	end,
	execute = function(plan, changed, callback)
		assert(plan == "plan" and not running)
		starts, running, completion = starts + 1, true, callback
		operation = { id = "operation:" .. starts, state = "running" }
		if fail_start then
			fail_start, running = false, false
			operation.state = "failed"
			error("synchronous start failure")
		end
		return operation.id
	end,
	cancel = function()
		running = false
		operation.state, operation.error = "cancelled", "cancelled"
	end,
}
local loader = {
	refresh = function() end,
	available = function()
		return not missing
	end,
	identity = function()
		return wraith.plugins.state("startup_init")
	end,
	initialize_one = function()
		if wraith.plugins.state("startup_init") == "loaded" then
			return false
		end
		wraith.plugins.load("startup_init", {}, { dependency = false })
		return true
	end,
}
local controller = startup.new(
	{ ordered = { { name = "app" } }, start = {} },
	store,
	loader,
	function() end,
	function() end,
	nil,
	store.execute
)
wraith.commands.create("wake", function(ctx)
	controller.wake(ctx.argument == "retry")
end, "wake", { arguments = true })
wraith.commands.create("finish", function(ctx)
	running = false
	operation.state = ctx.argument
	operation.error = ctx.argument == "failed" and "fixture failed" or nil
	missing = ctx.argument ~= "installed"
	completion(operation)
end, "finish", { arguments = true })
wraith.commands.create("cancel", function()
	assert(controller.cancel())
end)
wraith.commands.create("fail-start", function()
	fail_start = true
end)
wraith.commands.create("inspect", function(ctx)
	local actual = starts
		.. ":"
		.. tostring(controller.pending())
		.. ":"
		.. tostring(wraith.plugins.state("startup_init"))
		.. ":"
		.. init_runs
	assert(actual == ctx.argument, actual)
end, "inspect", { arguments = true })
`

// startupControllerSchedule delivers a wake through actual event scheduling without accepting its step.
func startupControllerSchedule(t *testing.T, r *Runtime, argument string) string {
	t.Helper()
	wake := submitManagerCommand(t, r, "wake", argument)
	if wake.Err != nil || wake.Manifest != nil || len(wake.Effects) != 1 {
		t.Fatalf("startup wake: %+v", wake)
	}
	observed := deliverManagerEvent(t, r, wake.Effects[0])
	if observed.Err != nil || observed.Manifest != nil || len(observed.Effects) != 1 || observed.Effects[0].Name != "schedule.callback" {
		t.Fatalf("startup observer: %+v", observed)
	}
	return observed.Effects[0].Argument
}

// startupControllerStep submits a scheduled startup callback without publishing its result.
func startupControllerStep(t *testing.T, r *Runtime, callback string) Result {
	t.Helper()
	pending, err := r.Submit(callback, "", nil, r.Manifest().Config)
	if err != nil {
		t.Fatal(err)
	}
	return receiveResult(t, pending)
}

// TestManagerStartupDuplicateWakeDoesNotRestartInstallation preserves one active physical operation.
func TestManagerStartupDuplicateWakeDoesNotRestartInstallation(t *testing.T) {
	r := openManagerRuntime(t, managerStartupController)
	first := startupControllerSchedule(t, r, "")
	second := startupControllerSchedule(t, r, "")
	for _, callback := range []string{first, second} {
		result := startupControllerStep(t, r, callback)
		if result.Err != nil || result.Manifest != nil || len(result.Effects) != 0 {
			t.Fatalf("installation start: %+v", result)
		}
	}
	managerCommand(t, r, "inspect", "1:true:nil:0")

	drainManagerEvents(t, r, submitManagerCommand(t, r, "finish", "installed"))
	managerCommand(t, r, "inspect", "1:false:loaded:1")
	result := submitManagerCommand(t, r, "wake", "retry")
	if result.Err != nil || len(result.Effects) != 0 {
		t.Fatalf("completed startup restarted: %+v", result)
	}
}

// TestManagerStartupFailedInstallationRequiresExplicitRetry keeps resume separate from another fetch.
func TestManagerStartupFailedInstallationRequiresExplicitRetry(t *testing.T) {
	r := openManagerRuntime(t, managerStartupController)
	drainManagerEvents(t, r, submitManagerCommand(t, r, "wake", ""))
	notices := drainManagerEvents(t, r, submitManagerCommand(t, r, "finish", "failed"))
	if len(notices) != 1 || notices[0] != "package startup: fixture failed; use /shroud retry or /shroud cancel" {
		t.Fatalf("failed operation lacks recovery guidance: %v", notices)
	}
	for range 2 {
		drainManagerEvents(t, r, submitManagerCommand(t, r, "wake", ""))
	}
	managerCommand(t, r, "inspect", "1:true:nil:0")
	drainManagerEvents(t, r, submitManagerCommand(t, r, "wake", "retry"))
	managerCommand(t, r, "inspect", "2:true:nil:0")
	drainManagerEvents(t, r, submitManagerCommand(t, r, "finish", "installed"))
	managerCommand(t, r, "inspect", "2:false:loaded:1")
}

// TestManagerStartupRejectedInitializationRetriesOnlyUnacceptedLifecycle keeps the startup marker live.
func TestManagerStartupRejectedInitializationRetriesOnlyUnacceptedLifecycle(t *testing.T) {
	r := openManagerRuntime(t, managerStartupController)
	drainManagerEvents(t, r, submitManagerCommand(t, r, "wake", ""))
	finished := submitManagerCommand(t, r, "finish", "installed")
	if finished.Err != nil || finished.Manifest != nil || len(finished.Effects) != 1 {
		t.Fatalf("installation completion: %+v", finished)
	}
	observed := deliverManagerEvent(t, r, finished.Effects[0])
	if observed.Err != nil || len(observed.Effects) != 1 {
		t.Fatalf("initialization scheduling: %+v", observed)
	}
	result := startupControllerStep(t, r, observed.Effects[0].Argument)
	if result.Err != nil || result.Manifest == nil {
		t.Fatalf("initialization publication: %+v", result)
	}
	if err := r.Acknowledge(result.Revision, false); err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(r.Manifest().Commands, func(command Command) bool { return command.Name == "initialized" }) {
		t.Fatal("rejected initialization retained its command")
	}
	managerCommand(t, r, "inspect", "1:true:nil:1")

	drainManagerEvents(t, r, submitManagerCommand(t, r, "wake", ""))
	managerCommand(t, r, "inspect", "1:false:loaded:2")
}

// TestManagerStartupCancellationIgnoresLateCompletion retires intent before active work settles.
func TestManagerStartupCancellationIgnoresLateCompletion(t *testing.T) {
	r := openManagerRuntime(t, managerStartupController)
	drainManagerEvents(t, r, submitManagerCommand(t, r, "wake", ""))
	queued := startupControllerSchedule(t, r, "retry")
	managerCommand(t, r, "cancel", "")
	managerCommand(t, r, "inspect", "1:false:nil:0")
	for _, result := range []Result{
		startupControllerStep(t, r, queued),
		submitManagerCommand(t, r, "finish", "installed"),
	} {
		if result.Err != nil || result.Manifest != nil || len(result.Effects) != 0 {
			t.Fatalf("cancelled startup advanced: %+v", result)
		}
	}
	managerCommand(t, r, "inspect", "1:false:nil:0")
}

// TestManagerStartupRejectedCancellationReconcilesActualStoreState retains intent without restarting cancelled work.
func TestManagerStartupRejectedCancellationReconcilesActualStoreState(t *testing.T) {
	r := openManagerRuntime(t, managerStartupController)
	drainManagerEvents(t, r, submitManagerCommand(t, r, "wake", ""))
	cancelled := submitManagerCommand(t, r, "cancel", "")
	if cancelled.Err != nil || cancelled.Manifest == nil {
		t.Fatalf("cancellation publication: %+v", cancelled)
	}
	if err := r.Acknowledge(cancelled.Revision, false); err != nil {
		t.Fatal(err)
	}
	drainManagerEvents(t, r, submitManagerCommand(t, r, "wake", ""))
	managerCommand(t, r, "inspect", "1:true:nil:0")

	drainManagerEvents(t, r, submitManagerCommand(t, r, "finish", "installed"))
	managerCommand(t, r, "inspect", "1:false:loaded:1")
}

// TestManagerStartupSynchronousFailureRetainsRecovery separates failed store state from accepted startup intent.
func TestManagerStartupSynchronousFailureRetainsRecovery(t *testing.T) {
	r := openManagerRuntime(t, managerStartupController)
	managerCommand(t, r, "fail-start", "")
	result := startupControllerStep(t, r, startupControllerSchedule(t, r, ""))
	if result.Err != nil || result.Manifest != nil || len(result.Effects) != 1 || !strings.Contains(result.Effects[0].Argument, "synchronous start failure") {
		t.Fatalf("the user was not told once: %+v", result)
	}
	drainManagerEvents(t, r, submitManagerCommand(t, r, "wake", ""))
	managerCommand(t, r, "inspect", "1:true:nil:0")

	drainManagerEvents(t, r, submitManagerCommand(t, r, "wake", "retry"))
	managerCommand(t, r, "inspect", "2:true:nil:0")
	drainManagerEvents(t, r, submitManagerCommand(t, r, "finish", "installed"))
	managerCommand(t, r, "inspect", "2:false:loaded:1")
}
