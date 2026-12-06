package plugin

import (
	"fmt"
	"strings"
	"testing"
)

// TestCompletionEntrySkipsRequestSweptAfterClaim covers a typed request that left the queue before the catalog changed.
// the accepted sweep settles it, so the existing liveness check keeps it out of Lua.
func TestCompletionEntrySkipsRequestSweptAfterClaim(t *testing.T) {
	e, r, request := completionActorFixture(t, countingCompleter, replacingCommand)
	call, err := r.BeginInvocation(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	defer call.Close()
	queued := claimCompletion(t, e, r, nil)

	acceptCompletionCommand(t, e, r, "change", "")
	if _, invalidated, ok := r.invocations.completionQuery(call.ID); !invalidated || !ok || r.InvocationValid(call.ID) {
		t.Fatal("accepted replacement did not settle the claimed request")
	}

	result := invokeQueued(t, e, r, queued)
	if result.Err == nil || !strings.Contains(result.Err.Error(), "no longer active") || result.Invocation != call.ID {
		t.Fatalf("swept request did not stop at the liveness check: %+v", result)
	}
	if result.Manifest != nil || len(result.Effects) != 0 || e.rollback != nil {
		t.Fatalf("swept request staged work: %+v", result)
	}
	if luaCount(e, "completer_runs") != 0 || luaCount(e, "replacement_runs") != 0 {
		t.Fatal("swept request entered a completer")
	}
	// one final event proves the dispatch error did not settle the request a second time.
	if event := receiveCompletionTerminal(t, call); event.Error != errCompletionStale.Error() || len(event.Data) != 0 {
		t.Fatalf("sweep did not own the terminal reply: %+v", event)
	}
	if len(r.queue) != 0 || len(r.waiting) != 0 {
		t.Fatal("swept request left queued work")
	}
}

// TestCompletionEntrySettlesRequestHeldBeforeClaim covers the order the sweep cannot see.
// a hold taken before the first claim shields the request, so the typed entry itself must refuse it.
func TestCompletionEntrySettlesRequestHeldBeforeClaim(t *testing.T) {
	for _, restored := range []bool{false, true} {
		t.Run(fmt.Sprint(restored), func(t *testing.T) {
			e, r, request := completionActorFixture(t, countingCompleter, overlayCommands)
			producer, _ := beginTestInvocation(t, r, `{}`)
			call, err := r.BeginInvocation(t.Context(), request)
			if err != nil {
				t.Fatal(err)
			}
			defer call.Close()
			start := receiveInvocationNotice(t, r.invocations)

			acceptCompletionCommand(t, e, r, "hold", call.ID)
			acceptCompletionCommand(t, e, r, "cover", "")
			if restored {
				acceptCompletionCommand(t, e, r, "uncover", "")
			}
			handle := luaText(e, "held_handle")
			if request.Completion.matchesCommand(r.Manifest()) != restored || e.scheduled[handle].deferred.phase != deferredHeld {
				t.Fatal("fixture did not hold the request beside the expected catalog")
			}
			if query, invalidated, ok := r.invocations.completionQuery(call.ID); query != request.Completion.Query || !invalidated || !ok || !r.InvocationValid(call.ID) {
				t.Fatal("accepted mismatch did not flag the shielded request")
			}

			result := invokeQueued(t, e, r, claimCompletionNotice(t, e, r, start, nil))
			if result.Err != nil || result.Manifest != nil || len(result.Effects) != 0 || result.Invocation != call.ID {
				t.Fatalf("invalidated first claim was not a silent refusal: %+v", result)
			}
			if luaCount(e, "completer_runs")+luaCount(e, "replacement_runs")+luaCount(e, "continuation_runs") != 0 {
				t.Fatal("invalidated first claim entered lua")
			}
			if event := receiveCompletionTerminal(t, call); event.Error != errCompletionStale.Error() || len(event.Data) != 0 {
				t.Fatalf("invalidated first claim was not settled stale: %+v", event)
			}
			if !r.InvocationValid(producer.ID) || e.scheduled[handle].deferred.phase != deferredHeld || e.rollback != nil {
				t.Fatal("refusal settled unrelated work or consumed the hold")
			}

			r.discardScheduled(e)
			e.maintainDeferred()
			if len(e.scheduled) != 0 || e.generations[call.ID] != 0 || len(r.queue) != 0 || len(r.waiting) != 0 {
				t.Fatal("settled request kept its hold or queued work")
			}
		})
	}
}

// TestCompletionQueryAccessorReportsRecordState pins what the actor may conclude from each kind of record.
func TestCompletionQueryAccessorReportsRecordState(t *testing.T) {
	e, r, request := completionActorFixture(t, countingCompleter, replacingCommand)
	producer, _ := beginTestInvocation(t, r, `{}`)
	begin := func() *Invocation {
		t.Helper()
		call, err := r.BeginInvocation(t.Context(), request)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(call.Close)
		return call
	}
	expect := func(name, id string, query CompletionQuery, invalidated, ok bool) {
		t.Helper()
		if got, flagged, found := r.invocations.completionQuery(id); got != query || flagged != invalidated || found != ok {
			t.Fatalf("%s record reported %+v, invalidated %t, ok %t", name, got, flagged, found)
		}
	}
	query := request.Completion.Query
	replied, swept, released := begin(), begin(), begin()

	expect("live", swept.ID, query, false, true)
	expect("provider", producer.ID, CompletionQuery{}, false, false)
	expect("unknown", "", CompletionQuery{}, false, false)

	if err := r.CommitInvocation(InvocationEffect{ID: replied.ID, Kind: "fail", Error: "probe"}); err != nil {
		t.Fatal(err)
	}
	expect("terminal", replied.ID, query, false, true)

	released.Close()
	expect("released", released.ID, CompletionQuery{}, false, false)

	acceptCompletionCommand(t, e, r, "change", "")
	if r.InvocationValid(swept.ID) {
		t.Fatal("accepted replacement left a direct request live")
	}
	// the flag also reaches records that settled earlier, so a delivered reply can still be told stale.
	expect("swept", swept.ID, query, true, true)
	expect("terminal before the sweep", replied.ID, query, true, true)

	r.invocations.close()
	expect("closed manager", swept.ID, CompletionQuery{}, false, false)
	expect("closed manager", replied.ID, CompletionQuery{}, false, false)
}
