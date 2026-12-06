package plugin

import (
	"strings"
	"testing"
)

// TestCompletionResumeGenerationsStayBounded recaptures one request until the generation limit refuses it.
// holding never renews the request: its native context and thirty second deadline stay the ones admission set.
func TestCompletionResumeGenerationsStayBounded(t *testing.T) {
	h := heldCompletionWith(t, `function(ctx)
	completer_runs = (completer_runs or 0) + 1
	local function capture(next)
		local ok, value = pcall(wraith.invocation.defer, next.invocation.id, capture)
		if ok then
			held_handle, captures = value, (captures or 0) + 1
			return nil
		end
		capture_error = tostring(value)
		return { { text = "settled", from = 7, to = 17 } }
	end
	return capture(ctx)
end`)
	e, r := h.e, h.r
	native := r.invocations.context(h.call.ID)
	deadline, bounded := native.Deadline()
	if !bounded {
		t.Fatal("completion was admitted without a deadline")
	}

	seen := map[string]bool{}
	for generation := 1; generation <= 8; generation++ {
		handle := luaText(e, "held_handle")
		if seen[handle] || luaCount(e, "captures") != generation || e.generations[h.call.ID] != uint8(generation) {
			t.Fatalf("generation %d reused a handle or lost its count: %q", generation, handle)
		}
		seen[handle] = true
		if slot := e.scheduled[handle]; slot.deferred.phase != deferredHeld || slot.deferred.start.ID != h.call.ID || !r.InvocationValid(h.call.ID) {
			t.Fatalf("generation %d is not an accepted hold on the request: %+v", generation, slot.deferred)
		}
		if current, _ := r.invocations.context(h.call.ID).Deadline(); r.invocations.context(h.call.ID) != native || !current.Equal(deadline) {
			t.Fatalf("generation %d changed the request's deadline", generation)
		}

		result := resumeCompletion(t, h, nil)
		if generation < 8 {
			if result.Err != nil || result.Manifest == nil || len(completionReplies(result)) != 0 {
				t.Fatalf("generation %d did not recapture: %+v", generation, result)
			}
			publishDeferredResult(t, e, r, true, nil)
			continue
		}

		// the eighth continuation is refused a ninth capture, catches it and settles by returning.
		if !strings.Contains(luaText(e, "capture_error"), "generation limit") || luaCount(e, "captures") != 8 || e.generations[h.call.ID] != 8 || len(e.scheduled) != 0 {
			t.Fatalf("ninth capture was not refused cleanly: %q", luaText(e, "capture_error"))
		}
		if current, _ := r.invocations.context(h.call.ID).Deadline(); r.invocations.context(h.call.ID) != native || !current.Equal(deadline) {
			t.Fatal("refused capture changed the request's deadline")
		}
		requireCompletionItems(t, r, h.call, result, h.request.Completion.Query, []CompletionItem{{Text: "settled", From: 7, To: 17}})
	}
	if luaCount(e, "completer_runs") != 1 || !r.InvocationValid(h.producer.ID) || len(r.queue) != 0 || len(r.waiting) != 0 {
		t.Fatal("generations entered the completer again, settled the producer or queued work")
	}
}
