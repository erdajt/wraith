package plugin

import "testing"

// TestDetachedSchedulesSharePendingCapacity bounds mixed startup and callback reservations.
func TestDetachedSchedulesSharePendingCapacity(t *testing.T) {
	r := openTestRuntime(t, `for i = 1, 64 do
	wraith.schedule(function()
		wraith.notify("startup")
	end, { detached = i % 2 == 0 })
end
assert(not pcall(wraith.schedule, function() end, { detached = true }))
wraith.commands.create("fill", function(ctx)
	for i = 1, 64 do
		wraith.schedule(function()
			wraith.notify("later")
		end, { detached = i % 2 == 0 })
	end
	if ctx.argument == "full" then
		assert(not pcall(wraith.schedule, function() end, { detached = true }))
	end
end, "fill", { arguments = true })`)
	pending, err := r.Submit("", "ready", nil, r.Manifest().Config)
	if err != nil {
		t.Fatal(err)
	}
	startup := receiveResult(t, pending)
	if startup.Err != nil || startup.Manifest == nil || len(startup.Effects) != 64 {
		t.Fatalf("startup reservations: %+v", startup)
	}
	if err := r.Acknowledge(startup.Revision, true); err != nil {
		t.Fatal(err)
	}
	filled := submitManagerCommand(t, r, "fill", "full")
	if filled.Err != nil || len(filled.Effects) != 64 {
		t.Fatalf("shared pending capacity: %+v", filled)
	}
	var discard []string
	for _, result := range []Result{startup, filled} {
		for _, effect := range result.Effects {
			discard = append(discard, effect.Argument)
		}
	}
	r.DiscardScheduled(discard)
	if again := submitManagerCommand(t, r, "fill", ""); again.Err != nil || len(again.Effects) != 64 {
		t.Fatalf("discard did not release mixed reservations: %+v", again)
	}
}

// TestDetachedScheduleFailureDoesNotSettleIncomingInvocation clears ambient ownership before failure.
func TestDetachedScheduleFailureDoesNotSettleIncomingInvocation(t *testing.T) {
	r := openTestRuntime(t, `wraith.providers.register("custom", {
	models = function() end,
	show = function() end,
	chat = function()
		wraith.schedule(function()
			error("detached failure")
		end, { detached = true })
	end,
})`)
	parent, start := beginTestInvocation(t, r, `null`)
	pending, err := r.SubmitInvocation(start, nil, r.Manifest().Config)
	if err != nil {
		t.Fatal(err)
	}
	birth := receiveResult(t, pending)
	if birth.Err != nil || len(birth.Effects) != 1 {
		t.Fatalf("schedule producer: %+v", birth)
	}
	other, _ := beginTestInvocation(t, r, `null`)
	pending, err = r.SubmitWithinInvocation(other.ID, birth.Effects[0].Argument, "", nil, r.Manifest().Config)
	if err != nil {
		t.Fatal(err)
	}
	failed := receiveResult(t, pending)
	if failed.Err == nil || failed.Invocation != "" || len(failed.Effects) != 0 {
		t.Fatalf("detached failure inherited request identity: %+v", failed)
	}
	if !r.InvocationValid(parent.ID) || !r.InvocationValid(other.ID) {
		t.Fatal("detached failure settled another invocation")
	}
}
