package plugin

import (
	"fmt"
	"reflect"
	"testing"

	lua "github.com/yuin/gopher-lua"
)

// TestCompletionPublicationInvalidatesOnlyAcceptedMismatches follows real overlays, rejection and exact identity
// restoration.
func TestCompletionPublicationInvalidatesOnlyAcceptedMismatches(t *testing.T) {
	for _, operation := range []string{"replace", "delete", "alias", "literal", "unrelated"} {
		for _, outcome := range []string{"live", "finished", "failed"} {
			for _, accepted := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/%s/accepted=%t", operation, outcome, accepted), func(t *testing.T) {
					e, r, request := completionPublicationFixture(t, operation)
					call, err := r.BeginInvocation(t.Context(), request)
					if err != nil {
						t.Fatal(err)
					}
					defer call.Close()
					var originalEvent InvocationEvent
					if outcome != "live" {
						effect := InvocationEffect{ID: call.ID, Kind: "finish", Data: []byte("[]")}
						if outcome == "failed" {
							effect = InvocationEffect{ID: call.ID, Kind: "fail", Error: "initial failure"}
						}
						if err := r.CommitInvocation(effect); err != nil {
							t.Fatal(err)
						}
						originalEvent = receiveCompletionTerminal(t, call)
					}
					result := stageCompletionPublication(t, e, r, "change", "")
					if operation == "replace" {
						candidate, _ := result.Manifest.LookupCommand("probe")
						proposed, completion := request, *request.Completion
						proposed.Completion = &completion
						completion.Binding, completion.Callback = candidate.Binding, candidate.Complete
						proposed.Binding = InvocationBinding{Kind: "completion", Name: "probe", Method: "complete", Owner: candidate.Binding.Owner, Lease: candidate.Binding.Lease, Callback: candidate.Complete}
						rejectCompletionRequest(t, r, proposed)
					}

					var admitted *Invocation
					publishDeferredResult(t, e, r, accepted, func() {
						if !request.Completion.matchesCommand(r.Manifest()) || !r.CompletionValid(call.ID, *request.Completion) {
							t.Error("unacknowledged replacement changed accepted authority")
						}
						var err error
						admitted, err = r.BeginInvocation(t.Context(), request)
						if err != nil {
							t.Fatalf("accepted baseline admission was blocked during publication: %v", err)
						}
					})
					defer admitted.Close()
					invalidated := accepted && operation != "unrelated"
					if r.CompletionValid(call.ID, *request.Completion) == invalidated || r.CompletionValid(admitted.ID, *request.Completion) == invalidated {
						t.Fatal("publication chose the wrong native completion authority")
					}
					if !invalidated {
						entry, _ := r.Manifest().LookupCommand("noop")
						result := invokeDeferredRequest(t, e, r, entry.Binding.Callback, "", nil)
						if result.Err != nil || result.Manifest != nil || !r.CompletionValid(call.ID, *request.Completion) {
							t.Fatal("callback without publication changed completion authority")
						}
						return
					}

					if outcome == "live" {
						event := receiveCompletionTerminal(t, call)
						if event.Error != errCompletionStale.Error() || len(event.Data) != 0 {
							t.Fatalf("direct mismatch did not settle before acknowledgment: %+v", event)
						}
						if err := r.CommitInvocation(InvocationEffect{ID: call.ID, Kind: "finish", Data: []byte("[]")}); err == nil {
							t.Fatal("post-publication stale success was accepted")
						}
					} else {
						r.invocations.mu.Lock()
						unchanged := reflect.DeepEqual(*r.invocations.records[call.ID].terminal, originalEvent)
						r.invocations.mu.Unlock()
						if !unchanged {
							t.Fatal("invalidation rewrote an already delivered terminal result")
						}
					}
					if r.InvocationValid(admitted.ID) {
						t.Fatal("publication missed a request admitted against the waiting baseline")
					}

					stageCompletionPublication(t, e, r, "restore", "")
					publishDeferredResult(t, e, r, true, nil)
					if !request.Completion.matchesCommand(r.Manifest()) || r.CompletionValid(call.ID, *request.Completion) || r.CompletionValid(admitted.ID, *request.Completion) {
						t.Fatal("exact definition restoration revived old native authority")
					}
					fresh, err := r.BeginInvocation(t.Context(), request)
					if err != nil {
						t.Fatalf("restored definition refused fresh work: %v", err)
					}
					fresh.Close()
				})
			}
		}
	}
}

// TestCompletionPublicationTracksSeparateCompleter invalidates a changed completer even when the entire execution
// binding stays identical.
func TestCompletionPublicationTracksSeparateCompleter(t *testing.T) {
	for _, accepted := range []bool{false, true} {
		t.Run(fmt.Sprint(accepted), func(t *testing.T) {
			e, _, request := nativeCompletionFixture(t)
			if err := e.L.DoString(`
register_pair("other", function() end, function()
	return {}
end)
`); err != nil {
				t.Fatal(err)
			}
			other, _ := e.manifest.LookupCommand("other")
			callback := e.callback(e.L, e.L.NewFunction(func(*lua.LState) int {
				command := e.commandLayers["probe"][0].command
				command.Complete = other.Complete
				e.setOwnedCommand(command)
				e.dirty = true
				return 0
			}))
			e.acceptExtensions()
			r := deferredActor(t, e)
			call, err := r.BeginInvocation(t.Context(), request)
			if err != nil {
				t.Fatal(err)
			}
			defer call.Close()
			result := invokeDeferredRequest(t, e, r, callback, "", nil)
			if result.Err != nil || result.Manifest == nil {
				t.Fatalf("private completer update did not stage: %+v", result)
			}
			candidate, ok := result.Manifest.LookupCommand("probe")
			if !ok || candidate.Binding != request.Completion.Binding || candidate.Complete != other.Complete {
				t.Fatal("fixture changed execution identity instead of only its genuine paired completer")
			}
			publishDeferredResult(t, e, r, accepted, nil)
			if r.CompletionValid(call.ID, *request.Completion) == accepted || r.InvocationValid(call.ID) == accepted {
				t.Fatal("publication ignored the separate completion callback identity")
			}
		})
	}
}
