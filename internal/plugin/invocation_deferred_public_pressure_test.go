package plugin

import (
	"context"
	"errors"
	"testing"
)

// TestPublicCleanupQueuePressureRetainsItsTypedClaim retries actual cleanup execution or scalar disposal after a held
// publication.
func TestPublicCleanupQueuePressureRetainsItsTypedClaim(t *testing.T) {
	for _, discard := range []bool{false, true} {
		t.Run(map[bool]string{false: "execute", true: "discard"}[discard], func(t *testing.T) {
			r := publicDeferredFixture(t)
			original, start := beginTestInvocation(t, r, `{"array":[],"object":{},"value":null}`)
			decidePublicDeferred(t, r, submitPublicInvocation(t, r, start, nil), true)
			r.AbortInvocation(original.ID, context.Canceled)
			notice := receivePublicCleanup(t, r)
			held := submitManagerCommand(t, r, "hold", "")
			if held.Err != nil || held.Manifest == nil {
				t.Fatalf("actor was not waiting for publication: %+v", held)
			}
			var queued []<-chan Result
			for range 1024 {
				pending, err := r.Submit("", "pressure", nil, r.Manifest().Config)
				if errors.Is(err, ErrQueueFull) {
					break
				}
				if err != nil {
					t.Fatal(err)
				}
				queued = append(queued, pending)
			}
			if pending, err := r.SubmitInvocation(notice, nil, r.Manifest().Config); !errors.Is(err, ErrQueueFull) || pending != nil {
				t.Fatalf("full queue admitted or lost cleanup: %v", err)
			}
			if err := r.DiscardInvocationCleanup(notice); !errors.Is(err, ErrQueueFull) {
				t.Fatalf("full queue accepted scalar disposal: %v", err)
			}

			decidePublicDeferred(t, r, held, false)
			for _, pending := range queued {
				if result := receiveResult(t, pending); result.Err != nil {
					t.Fatal(result.Err)
				}
			}
			if discard {
				if err := r.DiscardInvocationCleanup(notice); err != nil {
					t.Fatal(err)
				}
			}
			result := submitPublicInvocation(t, r, notice, map[string]any{"prompt": "after pressure"})
			if result.Err != nil || result.Manifest != nil {
				t.Fatalf("retried cleanup failed: %+v", result)
			}
			if discard && len(result.Effects) != 0 || !discard && (len(result.Effects) != 1 || result.Effects[0].Argument != "canceled:1:after pressure") {
				t.Fatalf("cleanup did not preserve the chosen retry operation: %+v", result)
			}
			duplicate := submitPublicInvocation(t, r, notice, nil)
			if duplicate.Err != nil || len(duplicate.Effects) != 0 {
				t.Fatal("retried cleanup remained runnable after consumption")
			}
		})
	}
}

// TestPublicCleanupSurvivesUnrelatedAcceptedPublication bypasses ordinary registry epochs without bypassing its owned
// native claim.
func TestPublicCleanupSurvivesUnrelatedAcceptedPublication(t *testing.T) {
	r := publicDeferredFixture(t)
	original, start := beginTestInvocation(t, r, `{"array":[],"object":{},"value":null}`)
	decidePublicDeferred(t, r, submitPublicInvocation(t, r, start, nil), true)
	original.Close()
	notice := receivePublicCleanup(t, r)
	held := submitManagerCommand(t, r, "hold", "")
	pending, err := r.SubmitInvocation(notice, map[string]any{"prompt": "new registry"}, r.Manifest().Config)
	if err != nil {
		t.Fatal(err)
	}
	decidePublicDeferred(t, r, held, true)
	result := receiveResult(t, pending)
	if result.Err != nil || len(result.Effects) != 1 || result.Effects[0].Argument != "released:1:new registry" {
		t.Fatalf("actual cleanup was rejected by unrelated registry publication: %+v", result)
	}
}
