package plugin

import (
	"slices"
	"testing"
)

// TestCompletionRoleSurvivesReplacementWhileHeld follows an id that only its live held request still retains.
func TestCompletionRoleSurvivesReplacementWhileHeld(t *testing.T) {
	e, r, request := completionActorFixture(t, `function(ctx)
	completer_runs = (completer_runs or 0) + 1
	held_handle = hold_private(function() end)
end`, replacingCommand)
	retired := request.Binding.Callback
	call, err := r.BeginInvocation(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	defer call.Close()

	result := invokeQueued(t, e, r, claimCompletion(t, e, r, nil))
	if result.Err != nil || result.Manifest == nil || result.Invocation != call.ID || luaCount(e, "completer_runs") != 1 {
		t.Fatalf("completer did not stage its hold: %+v", result)
	}
	publishDeferredResult(t, e, r, true, nil)
	if slot := e.scheduled[luaText(e, "held_handle")]; slot.deferred.phase != deferredHeld || slot.deferred.start.Binding.Callback != retired {
		t.Fatalf("accepted hold did not retain the typed start: %+v", slot.deferred)
	}

	result = stageCompletionPublication(t, e, r, "change", "")
	candidate, _ := result.Manifest.LookupCommand("probe")
	if !completerID(candidate.Complete) || candidate.Complete == retired {
		t.Fatalf("replacement did not allocate its own completer: %q", candidate.Complete)
	}
	publishDeferredResult(t, e, r, true, nil)
	e.pruneCallbacks()

	// the accepted catalog and the extension ledger no longer name the old id; the held request alone keeps it.
	if !r.InvocationValid(call.ID) || e.acceptedExtensions[retired] || r.CompletionValid(call.ID, *request.Completion) {
		t.Fatal("held completion was swept or kept its catalog authority")
	}
	requireCompleterPrivate(t, e, r, retired)
	requireCompleterPrivate(t, e, r, candidate.Complete)
	if e.callbackOwners[retired] != request.Binding.Owner || e.scheduled[luaText(e, "held_handle")].deferred.start.Binding.Callback != retired {
		t.Fatal("retained completer changed its owner or its held start")
	}

	call.Close()
	e.pruneCallbacks()
	if _, owned := e.callbackOwners[retired]; owned || e.functions[retired] != nil || r.InvocationValid(call.ID) {
		t.Fatal("released request kept its retired completer")
	}
	if _, err := r.Submit(retired, "", nil, e.manifest.Config); err == nil || len(r.queue) != 0 || len(r.waiting) != 0 {
		t.Fatalf("pruned completer id lost its refusal: %v", err)
	}
	requireCompleterPrivate(t, e, r, candidate.Complete)
	if luaCount(e, "completer_runs") != 1 || luaCount(e, "replacement_runs") != 0 {
		t.Fatal("retention entered a completer")
	}
}

// TestCompletionRoleSurvivesInFlightReplacement keeps both generations private while the host has not decided.
func TestCompletionRoleSurvivesInFlightReplacement(t *testing.T) {
	e, r, request := completionActorFixture(t, countingCompleter, replacingCommand)
	retired := request.Binding.Callback
	call, err := r.BeginInvocation(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	defer call.Close()
	start := receiveInvocationNotice(t, r.invocations)

	result := stageCompletionPublication(t, e, r, "change", "")
	candidate, _ := result.Manifest.LookupCommand("probe")
	if !completerID(candidate.Complete) || candidate.Complete == retired {
		t.Fatalf("replacement did not allocate its own completer: %q", candidate.Complete)
	}
	if slices.Contains(result.Manifest.Callbacks, retired) || slices.Contains(result.Manifest.Callbacks, candidate.Complete) || !slices.Contains(result.Manifest.Callbacks, candidate.Binding.Callback) {
		t.Fatalf("proposed registry exposed a completer or lost execution: %v", result.Manifest.Callbacks)
	}
	if !e.acceptedExtensions[retired] || e.acceptedExtensions[candidate.Complete] {
		t.Fatal("fixture did not retain the accepted generation through the extension ledger")
	}
	requireCompleterPrivate(t, e, r, retired)
	requireCompleterPrivate(t, e, r, candidate.Complete)

	publishDeferredResult(t, e, r, true, func() {
		if !r.InvocationValid(call.ID) || e.functions[retired] == nil {
			t.Error("undecided publication retired the accepted completer")
		}
	})
	if event := receiveCompletionTerminal(t, call); event.Error != errCompletionStale.Error() {
		t.Fatalf("accepted replacement did not settle the old request: %+v", event)
	}
	if _, err := r.SubmitInvocation(start, nil, e.manifest.Config); err == nil || len(r.queue) != 0 || len(r.waiting) != 0 {
		t.Fatalf("retired request reached the queue: %v", err)
	}

	e.pruneCallbacks()
	if _, owned := e.callbackOwners[retired]; owned || e.functions[retired] != nil || e.acceptedExtensions[retired] {
		t.Fatal("final retirement kept the old completer")
	}
	requireCompleterPrivate(t, e, r, candidate.Complete)
	runProbeCompletion(t, e, r, completionActorRequest(t, r, "probe"))
	if luaCount(e, "replacement_runs") != 1 || luaCount(e, "completer_runs") != 0 {
		t.Fatal("accepted generation did not run exactly its own completer")
	}
}
