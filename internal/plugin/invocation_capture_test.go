package plugin

import (
	"context"
	"reflect"
	"testing"
)

// TestInvocationCaptureKeepsNativeInputAndClaim preserves original data without consuming dispatch.
func TestInvocationCaptureKeepsNativeInputAndClaim(t *testing.T) {
	e, call, start := deferredFixture(t)
	want := string(start.Data)
	start.Data[0] = '!'
	start.Binding.Name = "forged"
	for range 2 {
		captured, err := e.invocations.capture(call.ID)
		if err != nil || string(captured.Data) != want || captured.Binding.Name != "deferred" || captured.ID != call.ID {
			t.Fatalf("native capture changed: %+v %v", captured, err)
		}
		captured.Data[0] = '?'
	}
	claimed, err := e.invocations.claim(call.ID)
	if err != nil || string(claimed.Data) != want {
		t.Fatalf("capture consumed or changed initial claim: %+v %v", claimed, err)
	}
	captured, err := e.invocations.capture(call.ID)
	if err != nil || !reflect.DeepEqual(captured, claimed) {
		t.Fatalf("nested capture after claim: %+v %v", captured, err)
	}
	if _, err := e.invocations.claim(call.ID); err == nil {
		t.Fatal("capture reset initial claim ownership")
	}
}

// TestInvocationCaptureRejectsEndedRequests never restores authority from retained terminal data.
func TestInvocationCaptureRejectsEndedRequests(t *testing.T) {
	for _, state := range []string{"completed", "canceled", "released", "closed", "unknown"} {
		t.Run(state, func(t *testing.T) {
			e, call, _ := deferredFixture(t)
			id := call.ID
			switch state {
			case "completed":
				if err := e.invocations.finish(id, nil, nil); err != nil {
					t.Fatal(err)
				}
			case "canceled":
				if err := e.invocations.finish(id, nil, context.Canceled); err != nil {
					t.Fatal(err)
				}
			case "released":
				call.Close()
			case "closed":
				e.invocations.close()
			case "unknown":
				id = "missing"
			}
			captured, err := e.invocations.capture(id)
			if err == nil || !reflect.DeepEqual(captured, InvocationStart{}) {
				t.Fatalf("captured ended request: %+v %v", captured, err)
			}
		})
	}
}
