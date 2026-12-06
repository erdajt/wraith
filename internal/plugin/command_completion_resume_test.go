package plugin

import (
	"fmt"
	"slices"
	"testing"
)

// resumeCompletion queues the held continuation through the unrelated producer and dispatches its receipt.
func resumeCompletion(t *testing.T, h heldCompletion, snapshot any) Result {
	t.Helper()
	handle := luaText(h.e, "held_handle")
	queued := stageCompletionPublication(t, h.e, h.r, "queue", h.producer.ID)
	if !slices.Equal(stagedArguments(queued, "schedule.callback"), []string{handle}) || queued.Effects[0].Invocation != h.producer.ID {
		t.Fatalf("producer did not stage the receipt under its own request: %+v", queued)
	}
	publishDeferredResult(t, h.e, h.r, true, nil)
	return invokeDeferredRequest(t, h.e, h.r, handle, h.producer.ID, snapshot)
}

// TestCompletionResumeRestoresQueryAndSettles runs a continuation that another live request resumed.
// it answers for the original request with that request's query and the workspace of the resuming dispatch.
func TestCompletionResumeRestoresQueryAndSettles(t *testing.T) {
	h := heldCompletionWith(t, resumingCompleter)
	e, r, query := h.e, h.r, h.request.Completion.Query
	setLuaScript(t, e, "reply_script", `
local query, invocation = ctx.data, ctx.invocation
seen_query = table.concat({
	query.name,
	query.typed_name,
	query.origin,
	query.line,
	query.argument,
	tostring(query.bang),
	tostring(query.cursor),
	tostring(query.argument_start),
}, "|")
seen_binding = table.concat({ invocation.id, invocation.kind, invocation.name, invocation.method }, "|")
seen_marker = ctx.marker
query.argument, ctx.marker = "mutated", "mutated"
return { { text = "resumed", from = 7, to = 17 } }, "ignored"`)

	snapshot := map[string]any{"marker": "fresh", "data": "forged", "invocation": map[string]any{"id": h.producer.ID, "kind": "forged"}}
	result := resumeCompletion(t, h, snapshot)
	want := fmt.Sprintf("%s|%s|%s|%s|%s|%t|%d|%d", query.Name, query.TypedName, query.Origin, query.Line, query.Argument, query.Bang, query.Cursor, query.ArgumentStart)
	if luaText(e, "seen_query") != want || luaText(e, "seen_binding") != h.call.ID+"|completion|probe|complete" || luaText(e, "seen_marker") != "fresh" {
		t.Fatalf("continuation saw another request or a stale workspace: %q %q %q", luaText(e, "seen_query"), luaText(e, "seen_binding"), luaText(e, "seen_marker"))
	}
	if result.Invocation != h.call.ID || result.Manifest != nil || luaCount(e, "continuation_runs") != 1 || luaCount(e, "completer_runs") != 1 {
		t.Fatalf("continuation did not run once for the original request: %+v", result)
	}
	for _, effect := range result.Effects {
		if effect.Invocation != h.call.ID {
			t.Fatalf("resumed reply belongs to the producer: %+v", effect)
		}
	}
	requireCompletionItems(t, r, h.call, result, query, []CompletionItem{{Text: "resumed", From: 7, To: 17}})

	r.discardScheduled(e)
	e.maintainDeferred()
	if !r.InvocationValid(h.producer.ID) || len(e.scheduled) != 0 || luaText(e, "cleanup_reasons") != "" || len(r.queue) != 0 || len(r.waiting) != 0 {
		t.Fatal("settling the resumed request touched its producer or left a consumed slot")
	}
}

// TestCompletionResumeFollowsTheOutcomeRule holds a continuation to the same single outcome as the completer.
func TestCompletionResumeFollowsTheOutcomeRule(t *testing.T) {
	const outcome = "command completion must return items, reply once or hold its request"
	kept := []CompletionItem{{Text: "kept", From: 7, To: 17}}
	for _, test := range []struct{ name, script, result string }{
		{"finish", `wraith.invocation.finish(ctx.invocation.id, { { text = "kept", from = 7, to = 17 } })`, "items"},
		{"fail", `wraith.invocation.fail(ctx.invocation.id, "probe")`, "probe"},
		{"recapture", `held_handle = wraith.invocation.defer(ctx.invocation.id, function()
	recaptured_runs = (recaptured_runs or 0) + 1
	return { { text = "kept", from = 7, to = 17 } }
end)`, "held"},
		{"nil", `wraith.notify("working")`, outcome},
		{"return and finish", "wraith.invocation.finish(ctx.invocation.id, {})\nreturn {}", outcome},
		{"return and recapture", "wraith.invocation.defer(ctx.invocation.id, function() end)\nreturn {}", outcome},
		{"malformed return", `return { { text = 5, from = 7, to = 7 } }`, "command completion: completion items take text, from and to"},
	} {
		t.Run(test.name, func(t *testing.T) {
			h := heldCompletionWith(t, resumingCompleter)
			e, r := h.e, h.r
			setLuaScript(t, e, "reply_script", test.script)
			first := luaText(e, "held_handle")
			result := resumeCompletion(t, h, nil)
			if _, kept := e.scheduled[first]; kept || result.Invocation != h.call.ID || luaCount(e, "continuation_runs") != 1 {
				t.Fatalf("receipt did not consume its continuation: %+v", result)
			}

			switch test.result {
			case "items":
				requireCompletionItems(t, r, h.call, result, h.request.Completion.Query, kept)
			case "probe":
				requireCompletionProbe(t, r, h.call, result)
			case "held":
				if result.Err != nil || result.Manifest == nil || len(completionReplies(result)) != 0 {
					t.Fatalf("recapture did not stage as the continuation's outcome: %+v", result)
				}
				publishDeferredResult(t, e, r, true, nil)
				if second := luaText(e, "held_handle"); second == first || e.generations[h.call.ID] != 2 || !r.InvocationValid(h.call.ID) {
					t.Fatal("recapture did not keep the request live under a new handle")
				}
				result = resumeCompletion(t, h, nil)
				if luaCount(e, "recaptured_runs") != 1 || luaCount(e, "continuation_runs") != 1 {
					t.Fatal("second receipt ran the wrong continuation")
				}
				requireCompletionItems(t, r, h.call, result, h.request.Completion.Query, kept)
			default:
				requireCompletionFailure(t, h.call, result, test.result)
				if e.rollback != nil || e.generations[h.call.ID] != 1 {
					t.Fatal("rejected continuation kept staged state")
				}
			}
			if !r.InvocationValid(h.producer.ID) {
				t.Fatal("continuation outcome settled its producer")
			}
		})
	}
}
