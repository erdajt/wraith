package plugin

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"testing"
)

// TestCompletionPublicationUsesAcceptedReservations preserves held work while permanently revoking stale suggestion
// authority. the held phase runs the native sweep consumer by hand, without claiming actor consumption of the existing
// hold.
func TestCompletionPublicationUsesAcceptedReservations(t *testing.T) {
	for _, phase := range []string{"held", "queued", "same transaction"} {
		t.Run(phase, func(t *testing.T) {
			e, r, request := completionPublicationFixture(t, "replace")
			call, err := r.BeginInvocation(t.Context(), request)
			if err != nil {
				t.Fatal(err)
			}
			defer call.Close()
			command := "hold"
			if phase == "same transaction" {
				command = "hold.change"
			}
			stageCompletionPublication(t, e, r, command, call.ID)
			handle := e.L.GetGlobal("target_handle").String()
			publishDeferredResult(t, e, r, true, nil)
			if phase == "queued" {
				stageCompletionPublication(t, e, r, "queue", "")
				publishDeferredResult(t, e, r, true, nil)
			}
			before := e.cloneScheduler().scheduled[handle]
			if phase != "same transaction" {
				stageCompletionPublication(t, e, r, "change", "")
				publishDeferredResult(t, e, r, true, nil)
			}
			if !r.InvocationValid(call.ID) || r.CompletionValid(call.ID, *request.Completion) || !reflect.DeepEqual(e.scheduled[handle], before) {
				t.Fatal("accepted mismatch consumed a protected reservation or retained suggestion authority")
			}

			stageCompletionPublication(t, e, r, "restore", "")
			publishDeferredResult(t, e, r, true, nil)
			if !request.Completion.matchesCommand(r.Manifest()) || r.CompletionValid(call.ID, *request.Completion) || !r.InvocationValid(call.ID) {
				t.Fatal("restoration cleared sticky state or ended still-protected native work")
			}
			if phase == "held" {
				ids := r.invocations.invalidateCompletions(r.Manifest(), nil)
				if !slices.Equal(ids, []string{call.ID}) || !r.InvocationValid(call.ID) {
					t.Fatal("sticky direct selection depended on a fresh definition mismatch or settled under the sweep lock")
				}
			}

			stageCompletionPublication(t, e, r, "cancel", "")
			publishDeferredResult(t, e, r, true, nil)
			event := receiveCompletionTerminal(t, call)
			if event.Error != context.Canceled.Error() || e.scheduled[handle].deferred.phase != deferredCanceling {
				t.Fatalf("accepted cancellation was replaced by stale settlement: %+v", event)
			}
		})
	}
}

// TestCompletionRejectedTransitionsChooseTheAcceptedHold distinguishes rejected birth from a restored accepted
// reservation.
func TestCompletionRejectedTransitionsChooseTheAcceptedHold(t *testing.T) {
	for _, operation := range []string{"birth", "resume"} {
		t.Run(operation, func(t *testing.T) {
			e, r, request := completionPublicationFixture(t, "replace")
			call, err := r.BeginInvocation(t.Context(), request)
			if err != nil {
				t.Fatal(err)
			}
			defer call.Close()
			stageCompletionPublication(t, e, r, "hold", call.ID)
			handle := e.L.GetGlobal("target_handle").String()
			publishDeferredResult(t, e, r, operation == "resume", nil)
			if operation == "resume" {
				stageCompletionPublication(t, e, r, "queue", "")
				publishDeferredResult(t, e, r, false, nil)
			} else if _, exists := e.scheduled[handle]; exists || e.generations[call.ID] != 0 {
				t.Fatal("rejected birth retained a reservation")
			}
			stageCompletionPublication(t, e, r, "change", "")
			publishDeferredResult(t, e, r, true, nil)
			if r.CompletionValid(call.ID, *request.Completion) || r.InvocationValid(call.ID) != (operation == "resume") {
				t.Fatal("mismatch selected a rejected scheduler state")
			}
			if operation == "resume" {
				if e.scheduled[handle].deferred.phase != deferredHeld {
					t.Fatal("rejected resume did not restore the accepted hold")
				}
			} else if event := receiveCompletionTerminal(t, call); event.Error != errCompletionStale.Error() {
				t.Fatalf("rejected capture protected stale direct work: %+v", event)
			}
		})
	}
}

// TestCompletionPublicationPreservesFirstTerminalCause includes canceled contexts whose native terminal callback has
// not run.
func TestCompletionPublicationPreservesFirstTerminalCause(t *testing.T) {
	for _, terminal := range []bool{false, true} {
		t.Run(fmt.Sprint(terminal), func(t *testing.T) {
			e, r, request := completionPublicationFixture(t, "replace")
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			call, err := r.BeginInvocation(ctx, request)
			if err != nil {
				t.Fatal(err)
			}
			defer call.Close()
			r.invocations.mu.Lock()
			stopped := r.invocations.records[call.ID].stop()
			r.invocations.mu.Unlock()
			if !stopped {
				t.Fatal("terminal callback ran before the cancellation ordering fixture")
			}
			cancel()
			if terminal {
				r.AbortInvocation(call.ID, context.Canceled)
			}
			stageCompletionPublication(t, e, r, "change", "")
			publishDeferredResult(t, e, r, true, nil)
			want := errCompletionStale.Error()
			if terminal {
				want = context.Canceled.Error()
			}
			if event := receiveCompletionTerminal(t, call); event.Error != want || len(event.Data) != 0 || r.CompletionValid(call.ID, *request.Completion) {
				t.Fatalf("publication changed first-wins explicit-cause ordering: %+v", event)
			}
		})
	}
}
