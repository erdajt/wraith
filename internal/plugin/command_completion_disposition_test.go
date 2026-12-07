package plugin

import (
	"testing"
)

// dispositionPrelude names what every outcome script needs.
const dispositionPrelude = `
local reply, id = wraith.invocation, ctx.invocation.id
local items = { { text = "kept", from = 7, to = 17 } }
local function hold()
	held_handle = reply.defer(id, function() end)
	return held_handle
end
`

// TestCompletionDispositionAcceptsOneOutcome allows returned items, one reply or a live hold, and nothing else alongside.
func TestCompletionDispositionAcceptsOneOutcome(t *testing.T) {
	kept := []CompletionItem{{Text: "kept", From: 7, To: 17}}
	for _, test := range []struct{ name, script, outcome string }{
		{"return", `return items`, "items"},
		{"return with background work", "wraith.schedule(function() end)\nwraith.timer.start(1000, function() end)\nreturn items", "items"},
		{"finish", `reply.finish(id, items)`, "items"},
		{"fail", `reply.fail(id, "probe")`, "probe"},
		{"hold", `hold()`, "held"},
		{"hold then resume", "assert(reply.resume(hold()))", "held"},
		{"caught emit then return", "assert(not pcall(reply.emit, id, {}))\nreturn items", "items"},
		{"caught malformed finish then return", "assert(not pcall(reply.finish, id, { { text = 5 } }))\nreturn items", "items"},
		{"caught duplicate then nil", "reply.finish(id, items)\nassert(not pcall(reply.finish, id, {}))\nassert(not pcall(reply.fail, id, \"late\"))", "items"},
	} {
		t.Run(test.name, func(t *testing.T) {
			e, r, request := completionActorFixture(t, scriptedCompleter, "")
			call, result := runCompletionScript(t, e, r, request, dispositionPrelude+test.script)
			switch test.outcome {
			case "items":
				requireCompletionItems(t, r, call, result, request.Completion.Query, kept)
			case "probe":
				requireCompletionProbe(t, r, call, result)
			case "held":
				if result.Err != nil || result.Manifest == nil || len(completionReplies(result)) != 0 {
					t.Fatalf("hold did not stage as the request's only outcome: %+v", result)
				}
				publishDeferredResult(t, e, r, true, nil)
				if slot := e.scheduled[luaText(e, "held_handle")]; slot.deferred.start.ID != call.ID || !r.InvocationValid(call.ID) || e.generations[call.ID] != 1 {
					t.Fatalf("accepted hold did not keep its request live: %+v", slot.deferred)
				}
			}
		})
	}
}

// TestCompletionDispositionRejectsOtherOutcomes fails the request once and restores what the callback staged.
func TestCompletionDispositionRejectsOtherOutcomes(t *testing.T) {
	e, r, request := completionActorFixture(t, scriptedCompleter, "")
	const outcome, conflict = "command completion must return items, reply once or hold its request", "terminal invocation reply conflicts with a deferred transition"
	for _, test := range []struct{ name, script, message string }{
		{"nil with nothing", ``, outcome},
		{"explicit nil", `return nil`, outcome},
		{"nil with a schedule", `wraith.schedule(function() end)`, outcome},
		{"nil with a resource", `wraith.timer.start(1000, function() end)`, outcome},
		{"nil with a notice", `wraith.notify("working")`, outcome},
		{"nil after capture and cancel", `assert(reply.cancel_deferred(hold()))`, outcome},
		{"return and finish", "reply.finish(id, items)\nreturn items", outcome},
		{"return and fail", "reply.fail(id, \"probe\")\nreturn items", outcome},
		{"return and hold", "hold()\nreturn items", outcome},
		{"return and queued hold", "assert(reply.resume(hold()))\nreturn items", outcome},
		{"finish and hold", "hold()\nreply.finish(id, items)", outcome},
		{"fail and hold", "reply.fail(id, \"probe\")\nhold()", outcome},
		// a canceled capture is no live hold, so these pass the outcome rule and meet the deferred check instead.
		{"return after capture and cancel", "assert(reply.cancel_deferred(hold()))\nreturn items", conflict},
		{"finish after capture and cancel", "assert(reply.cancel_deferred(hold()))\nreply.finish(id, items)", conflict},
	} {
		t.Run(test.name, func(t *testing.T) {
			scheduled, resources, functions := len(e.scheduled), len(e.resources), len(e.functions)
			call, result := runCompletionScript(t, e, r, request, dispositionPrelude+`wraith.commands.create("leaked", function() end)
`+test.script)
			requireCompletionFailure(t, call, result, test.message)
			if _, leaked := e.manifest.LookupCommand("leaked"); leaked || e.rollback != nil || len(e.functions) != functions {
				t.Fatal("rejected outcome kept registry changes")
			}
			if len(e.scheduled) != scheduled || len(e.resources) != resources || e.generations[call.ID] != 0 {
				t.Fatalf("rejected outcome kept scheduled work: %d slots, %d resources", len(e.scheduled), len(e.resources))
			}
		})
	}
}

// TestCompletionDispositionCountsOnlyItsOwnRequest ignores replies and holds that belong to another live request.
func TestCompletionDispositionCountsOnlyItsOwnRequest(t *testing.T) {
	e, r, request := completionActorFixture(t, scriptedCompleter, overlayCommands)
	other, _ := beginTestInvocation(t, r, `{}`)
	defer other.Close()
	acceptCompletionCommand(t, e, r, "hold", other.ID)
	foreign := luaText(e, "held_handle")
	if slot := e.scheduled[foreign]; slot.deferred.phase != deferredHeld || slot.deferred.start.ID != other.ID {
		t.Fatalf("unrelated request did not hold: %+v", slot.deferred)
	}
	setLuaText(e, "other_id", other.ID)
	kept := []CompletionItem{{Text: "kept", From: 7, To: 17}}

	call, result := runCompletionScript(t, e, r, request, `return { { text = "kept", from = 7, to = 17 } }`)
	requireCompletionItems(t, r, call, result, request.Completion.Query, kept)
	call, result = runCompletionScript(t, e, r, request, `wraith.notify("working")`)
	requireCompletionFailure(t, call, result, "command completion must return items, reply once or hold its request")

	// the other request's reply is out of the completer's reach, so no foreign reply can stand in for its own.
	call, result = runCompletionScript(t, e, r, request, "assert(not pcall(wraith.invocation.fail, other_id, \"probe\"))\nreturn { { text = \"kept\", from = 7, to = 17 } }")
	requireCompletionItems(t, r, call, result, request.Completion.Query, kept)
	if !r.InvocationValid(other.ID) {
		t.Fatal("completer settled a request it does not own")
	}
	if e.scheduled[foreign].deferred.phase != deferredHeld || luaCount(e, "completer_runs") != 3 {
		t.Fatal("completions disturbed the unrelated hold")
	}
}
