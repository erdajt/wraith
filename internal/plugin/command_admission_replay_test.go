package plugin

import (
	"reflect"
	"strings"
	"testing"
)

// TestPreparedReplayRejectsChangedInputBeforeProjectionCommit keeps saved context validation inside synchronous
// admission.
func TestPreparedReplayRejectsChangedInputBeforeProjectionCommit(t *testing.T) {
	for _, changed := range []string{"target", "session", "mode"} {
		t.Run(changed, func(t *testing.T) {
			r, call := preparedCommandFixture(t)
			call.Origin = "replay"
			call.Input = &CommandInput{Target: strings.Repeat("a", 64), Session: "original", Mode: "prompt.normal"}
			snapshot := map[string]any{
				"target":  call.Input.Target,
				"session": map[string]any{"id": call.Input.Session},
				"input":   map[string]any{"mode": call.Input.Mode},
			}
			switch changed {
			case "target":
				snapshot["target"] = strings.Repeat("b", 64)
			case "session":
				snapshot["session"] = map[string]any{"id": "different"}
			case "mode":
				snapshot["input"] = map[string]any{"mode": "prompt.insert"}
			}
			before := preparedSurfaceSnapshot(r.Surfaces())
			r.mu.Lock()
			waiting, queued := len(r.waiting), len(r.queue)
			r.mu.Unlock()
			pending, deltas, err := r.SubmitCommandPrepared(call, snapshot, r.Manifest().Config, "", []NativeProjection{{Slot: "prompt", Lines: []string{""}}})
			if err == nil || !strings.Contains(err.Error(), "replay input changed") || pending != nil || len(deltas) != 0 {
				t.Fatalf("stale replay was admitted: %v", err)
			}
			if !reflect.DeepEqual(before, preparedSurfaceSnapshot(r.Surfaces())) {
				t.Fatal("stale replay changed native projections")
			}
			r.mu.Lock()
			unchanged := len(r.waiting) == waiting && len(r.queue) == queued
			r.mu.Unlock()
			if !unchanged {
				t.Fatal("stale replay allocated a waiter or queue entry")
			}
		})
	}
}

// TestPreparedManagedReplayDetachesOriginalInput retains valid replay constraints through queued execution.
func TestPreparedManagedReplayDetachesOriginalInput(t *testing.T) {
	r, call := preparedCommandFixture(t)
	invocation, _ := beginTestInvocation(t, r, "null")
	held := holdCommandAdmission(t, r, false)
	call.Origin = "replay"
	call.Input = &CommandInput{Target: strings.Repeat("a", 64), Session: "original", Mode: "prompt.normal"}
	snapshot := map[string]any{
		"target":  call.Input.Target,
		"session": map[string]any{"id": call.Input.Session},
		"input":   map[string]any{"mode": call.Input.Mode},
	}
	pending, _, err := r.SubmitCommandPrepared(call, snapshot, r.Manifest().Config, invocation.ID, []NativeProjection{{Slot: "prompt", Lines: []string{""}}})
	if err != nil {
		t.Fatal(err)
	}
	call.Input.Target = strings.Repeat("b", 64)
	snapshot["session"].(map[string]any)["id"] = "changed"
	if err := r.Acknowledge(held.Revision, false); err != nil {
		t.Fatal(err)
	}
	result := receiveResult(t, pending)
	if result.Err != nil || result.Invocation != invocation.ID || len(result.Effects) != 1 || result.Effects[0].Argument != "executed" {
		t.Fatalf("managed replay lost its detached input constraints: %+v", result)
	}
}
