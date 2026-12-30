package plugin

import (
	"context"
	"testing"
)

// TestNativeCompletionSharesInvocationCapacity applies native active and retained budgets to the new kind.
func TestNativeCompletionSharesInvocationCapacity(t *testing.T) {
	for _, retained := range []bool{false, true} {
		name, limit := "active", 32
		if retained {
			name, limit = "retained", 128
		}
		t.Run(name, func(t *testing.T) {
			_, r, request := nativeCompletionFixture(t)
			var calls []*Invocation
			for range limit {
				call, err := r.BeginInvocation(t.Context(), request)
				if err != nil {
					t.Fatalf("native capacity ended at %d: %v", len(calls), err)
				}
				calls = append(calls, call)
				if retained {
					r.AbortInvocation(call.ID, context.Canceled)
				}
			}
			rejectCompletionRequest(t, r, request)

			calls[0].Close()
			recovered, err := r.BeginInvocation(t.Context(), request)
			if err != nil {
				t.Fatalf("released capacity was not reusable: %v", err)
			}
			recovered.Close()
			for _, call := range calls[1:] {
				call.Close()
			}
		})
	}
}

// TestNativeCompletionCanceledAdmissionAllocatesNothing preserves counters for canceled callers and unavailable
// runtimes.
func TestNativeCompletionCanceledAdmissionAllocatesNothing(t *testing.T) {
	for _, state := range []string{"caller canceled", "runtime canceled", "manager closed"} {
		t.Run(state, func(t *testing.T) {
			_, r, request := nativeCompletionFixture(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			switch state {
			case "caller canceled":
				cancel()
			case "runtime canceled":
				r.ctx = ctx
				cancel()
			case "manager closed":
				r.invocations.close()
			}

			call, err := r.BeginInvocation(ctx, request)
			if err == nil || call != nil {
				t.Fatalf("unavailable invocation admitted: %v", err)
			}
			r.invocations.mu.Lock()
			defer r.invocations.mu.Unlock()
			if r.invocations.serial != 0 || len(r.invocations.records) != 0 || len(r.invocations.startQueue) != 0 {
				t.Fatal("unavailable admission allocated native state")
			}
		})
	}
}
