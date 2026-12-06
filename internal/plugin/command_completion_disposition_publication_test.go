package plugin

import (
	"slices"
	"testing"
)

// TestCompletionDispositionFollowsPublicationOrder covers a completer that replaces its own definition while returning items.
// the actor does not recheck the staged definition, so the host's order of acknowledgement and commit decides the outcome.
func TestCompletionDispositionFollowsPublicationOrder(t *testing.T) {
	for _, order := range []string{"accepted then commit", "commit then accepted", "rejected then commit"} {
		t.Run(order, func(t *testing.T) {
			e, r, request := completionActorFixture(t, `function(ctx)
	completer_runs = (completer_runs or 0) + 1
	register_pair("probe", function() end, function(next)
		replacement_runs = (replacement_runs or 0) + 1
		wraith.invocation.fail(next.invocation.id, "probe")
	end, true)
	return { { text = "kept", from = 7, to = 17 } }
end`, "")
			want, err := EncodeCompletionItems(request.Completion.Query, []CompletionItem{{Text: "kept", From: 7, To: 17}})
			if err != nil {
				t.Fatal(err)
			}
			call, err := r.BeginInvocation(t.Context(), request)
			if err != nil {
				t.Fatal(err)
			}
			defer call.Close()

			result := invokeQueued(t, e, r, claimCompletion(t, e, r, nil))
			replies := completionReplies(result)
			if result.Err != nil || result.Manifest == nil || len(replies) != 1 || replies[0].Kind != "finish" || string(replies[0].Data) != string(want) {
				t.Fatalf("self-replacing completer did not stage its items beside a registry: %+v", result)
			}
			if candidate, _ := result.Manifest.LookupCommand("probe"); candidate.Complete == request.Binding.Callback || !r.CompletionValid(call.ID, *request.Completion) {
				t.Fatal("staged replacement kept the old completer or already revoked the request")
			}

			switch order {
			case "accepted then commit":
				publishDeferredResult(t, e, r, true, nil)
				if err := r.CommitInvocation(replies[0]); err == nil {
					t.Fatal("reply committed after the accepted sweep settled its request")
				}
				if event := receiveCompletionTerminal(t, call); event.Error != errCompletionStale.Error() || len(event.Data) != 0 {
					t.Fatalf("accepted replacement did not settle the request stale: %+v", event)
				}
			case "commit then accepted":
				if err := r.CommitInvocation(replies[0]); err != nil {
					t.Fatal(err)
				}
				publishDeferredResult(t, e, r, true, nil)
				if event := receiveCompletionTerminal(t, call); event.Error != "" || string(event.Data) != string(want) {
					t.Fatalf("later publication changed a committed reply: %+v", event)
				}
			case "rejected then commit":
				publishDeferredResult(t, e, r, false, nil)
				if !r.InvocationValid(call.ID) || !r.CompletionValid(call.ID, *request.Completion) {
					t.Fatal("rejected replacement settled or revoked the request")
				}
				if err := r.CommitInvocation(replies[0]); err != nil {
					t.Fatal(err)
				}
				if event := receiveCompletionTerminal(t, call); event.Error != "" || string(event.Data) != string(want) {
					t.Fatalf("reply did not commit after the rejection: %+v", event)
				}
			}

			// only a rejected replacement leaves the answer usable; the host must check before display.
			if r.CompletionValid(call.ID, *request.Completion) != (order == "rejected then commit") {
				t.Fatalf("completion validity does not match the %s order", order)
			}
			current, _ := r.Manifest().LookupCommand("probe")
			if (current.Complete == request.Binding.Callback) != (order == "rejected then commit") || slices.Contains(r.Manifest().Callbacks, current.Complete) {
				t.Fatal("accepted catalog does not match the host's decision")
			}
			if luaCount(e, "completer_runs") != 1 || luaCount(e, "replacement_runs") != 0 || len(r.queue) != 0 || len(r.waiting) != 0 {
				t.Fatal("publication order entered a completer again or queued work")
			}
		})
	}
}
