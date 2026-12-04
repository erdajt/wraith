package plugin

import (
	"context"
	"math"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// TestCleanupAdmissionRefusalKeepsItsClaim retries the same native obligation after synchronous validation fails.
func TestCleanupAdmissionRefusalKeepsItsClaim(t *testing.T) {
	for _, refusal := range []string{"snapshot encoding", "snapshot size", "config encoding", "queue full", "delivery kind", "foreign token"} {
		t.Run(refusal, func(t *testing.T) {
			e, r, _, start := cleanupFixture(t, `return function()
	wraith.notify("retry succeeded")
end`)
			before := e.cloneScheduler()
			candidate := start
			configuration := e.manifest.Config
			var snapshot any
			switch refusal {
			case "snapshot encoding":
				snapshot = make(chan int)
			case "snapshot size":
				snapshot = strings.Repeat("x", 1<<20)
			case "config encoding":
				configuration.Temperature = math.NaN()
			case "queue full":
				for range cap(r.queue) {
					if _, err := r.Submit("queued", "", nil, configuration); err != nil {
						t.Fatal(err)
					}
				}
			case "delivery kind":
				candidate.Delivery = InvocationDelivery(255)
			case "foreign token":
				candidate.ID = "lua.cleanup.other.1"
			}
			queued, waiting := len(r.queue), len(r.waiting)

			reply, err := r.SubmitInvocation(candidate, snapshot, configuration)
			if err == nil || reply != nil || len(r.queue) != queued || len(r.waiting) != waiting || !reflect.DeepEqual(e.cloneScheduler(), before) {
				t.Fatalf("refusal consumed claim or allocated work: %v", err)
			}
			for len(r.queue) != 0 {
				req := <-r.queue
				req.reply.resolve(Result{Err: context.Canceled})
				delete(r.waiting, req.reply)
			}

			result := invokeCleanupNotice(t, e, r, start, nil, nil)
			if result.Err != nil || len(result.Effects) != 1 || result.Effects[0].Argument != "retry succeeded" {
				t.Fatalf("cleanup was not retryable after refusal: %+v", result)
			}
		})
	}
}

// TestCleanupAdmissionEncodesOutsideRuntimeLocks permits a snapshot reader to inspect current native state.
func TestCleanupAdmissionEncodesOutsideRuntimeLocks(t *testing.T) {
	e, r, _, start := cleanupFixture(t, `return function()
	wraith.notify("encoded")
end`)
	var calls atomic.Int32
	type admission struct {
		reply <-chan Result
		err   error
	}
	finished := make(chan admission, 1)
	go func() {
		reply, err := r.SubmitInvocation(start, admissionReadSnapshot{r, &calls}, e.manifest.Config)
		finished <- admission{reply, err}
	}()
	var admitted admission
	select {
	case admitted = <-finished:
	case <-time.After(3 * time.Second):
		t.Fatal("cleanup snapshot encoding deadlocked on native readers")
	}
	if admitted.err != nil || admitted.reply == nil || calls.Load() != 1 {
		t.Fatalf("reentrant encoding failed: calls=%d error=%v", calls.Load(), admitted.err)
	}

	req := <-r.queue
	result := e.invoke(t.Context(), req)
	req.reply.resolve(result)
	delete(r.waiting, req.reply)
	result = receiveResult(t, admitted.reply)
	if result.Err != nil || len(result.Effects) != 1 || result.Effects[0].Argument != "encoded" {
		t.Fatalf("encoded cleanup failed to dispatch: %+v", result)
	}
}
