package plugin

import "testing"

// TestPublicDeferredGenerationsPersistAcrossConsumedIntervals counts only accepted captures through the actual serve
// loop.
func TestPublicDeferredGenerationsPersistAcrossConsumedIntervals(t *testing.T) {
	r := openTestRuntime(t, `local handle
local function continuation(ctx)
	if ctx.argument == "recapture" then
		handle = wraith.invocation.defer(ctx.invocation.id, continuation)
	else
		wraith.notify("consumed")
	end
end
local function capture(ctx)
	local ok, value = pcall(wraith.invocation.defer, ctx.invocation.id, continuation)
	if ok then
		handle = value
		wraith.notify(handle)
	else
		assert(tostring(value):find("generation limit", 1, true))
		wraith.invocation.emit(ctx.invocation.id, { content = "still active" })
	end
end
wraith.providers.register("deferred", {
	models = function() end,
	show = function() end,
	chat = capture,
})
wraith.commands.create("capture", capture)
wraith.commands.create("resume", function()
	assert(wraith.invocation.resume(handle))
end)`)
	original, start := beginTestInvocation(t, r, `{}`)
	entry, ok := r.Manifest().LookupCommand("capture")
	if !ok {
		t.Fatal("capture command is missing")
	}
	seen := map[string]bool{}
	for generation := 1; generation <= 8; generation++ {
		var birth Result
		if generation == 1 {
			birth = submitPublicInvocation(t, r, start, nil)
		} else {
			pending, err := r.SubmitWithinInvocation(original.ID, entry.Binding.Callback, "", nil, r.Manifest().Config)
			if err != nil {
				t.Fatal(err)
			}
			birth = receiveResult(t, pending)
		}
		decidePublicDeferred(t, r, birth, true)
		if len(birth.Effects) != 1 || birth.Effects[0].Name != "notify" || seen[birth.Effects[0].Argument] {
			t.Fatalf("generation %d did not create a fresh handle: %+v", generation, birth)
		}
		handle := birth.Effects[0].Argument
		seen[handle] = true
		resumed := submitManagerCommand(t, r, "resume", "")
		decidePublicDeferred(t, r, resumed, true)
		if len(resumed.Effects) != 1 || resumed.Effects[0].Name != "schedule.callback" || resumed.Effects[0].Argument != handle {
			t.Fatalf("generation %d lost its receipt: %+v", generation, resumed)
		}
		argument := "consume"
		if generation == 1 {
			argument = "recapture"
		}
		pending, err := r.Submit(handle, "", map[string]any{"argument": argument}, r.Manifest().Config)
		if err != nil {
			t.Fatal(err)
		}
		result := receiveResult(t, pending)
		if generation == 1 {
			decidePublicDeferred(t, r, result, false)
			pending, err = r.Submit(handle, "", nil, r.Manifest().Config)
			if err != nil {
				t.Fatal(err)
			}
			if duplicate := receiveResult(t, pending); duplicate.Err != nil || duplicate.Manifest != nil || len(duplicate.Effects) != 0 {
				t.Fatal("rejected recapture resurrected its consumed predecessor")
			}
		} else if result.Err != nil || result.Manifest != nil || len(result.Effects) != 1 || result.Effects[0].Argument != "consumed" {
			t.Fatalf("generation %d did not consume its reservation: %+v", generation, result)
		}
		if !r.InvocationValid(original.ID) {
			t.Fatal("consumption ended native authority without a terminal reply")
		}
	}

	pending, err := r.SubmitWithinInvocation(original.ID, entry.Binding.Callback, "", nil, r.Manifest().Config)
	if err != nil {
		t.Fatal(err)
	}
	ninth := receiveResult(t, pending)
	if ninth.Err != nil || ninth.Manifest != nil || len(ninth.Effects) != 1 || ninth.Effects[0].Name != "invocation.reply" || !r.InvocationValid(original.ID) {
		t.Fatalf("caught ninth capture damaged current authority: %+v", ninth)
	}
	if reply := ninth.Effects[0].Data.(InvocationEffect); reply.ID != original.ID || reply.Kind != "emit" {
		t.Fatalf("caught refusal did not retain the original stream: %+v", reply)
	}
}
