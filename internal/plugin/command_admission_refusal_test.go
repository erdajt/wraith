package plugin

import (
	"errors"
	"math"
	"reflect"
	"strings"
	"testing"
)

// TestPreparedCommandRefusalsPreserveNativeState rejects invalid work without consuming queue or surface capacity.
func TestPreparedCommandRefusalsPreserveNativeState(t *testing.T) {
	for _, name := range []string{
		"invalid call", "stale binding", "retired owner", "closed store", "closed runtime", "inactive invocation",
		"nil snapshot", "array snapshot", "snapshot value", "oversized snapshot", "invalid config", "invalid slot", "duplicate slot",
		"too many slots", "invalid utf8", "terminal control", "oversized line", "oversized projection",
	} {
		t.Run(name, func(t *testing.T) {
			r, call := preparedCommandFixture(t)
			m := r.Manifest()
			var snapshot any = map[string]any{}
			invocationID := ""
			projections := []NativeProjection{{Slot: "prompt", Lines: []string{""}}}
			switch name {
			case "invalid call":
				call.SourceOrigin = "invalid"
			case "stale binding":
				call.Binding.Callback += ".stale"
			case "retired owner":
				r.Surfaces().RevokeOwner(call.Binding.Owner)
			case "closed store":
				r.Surfaces().close()
			case "closed runtime":
				r.Close()
				<-r.Done()
			case "inactive invocation":
				invocation, _ := beginTestInvocation(t, r, "null")
				invocationID = invocation.ID
				invocation.Close()
			case "nil snapshot":
				snapshot = nil
			case "array snapshot":
				snapshot = []string{"invalid"}
			case "snapshot value":
				snapshot = map[string]any{"unsupported": make(chan struct{})}
			case "oversized snapshot":
				snapshot = map[string]any{"text": strings.Repeat("x", 1<<20)}
			case "invalid config":
				m.Config.Temperature = math.NaN()
			case "invalid slot":
				projections[0].Slot = "other"
			case "duplicate slot":
				projections = append(projections, projections[0])
			case "too many slots":
				projections = append(projections, projections[0], projections[0])
			case "invalid utf8":
				projections[0].Lines = []string{string([]byte{0xff})}
			case "terminal control":
				projections[0].Lines = []string{"\x1b[2J"}
			case "oversized line":
				projections[0].Lines = []string{strings.Repeat("x", 65537)}
			case "oversized projection":
				projections[0].Lines = make([]string, 65)
				for i := range projections[0].Lines {
					projections[0].Lines[i] = strings.Repeat("x", 65536)
				}
			}
			before := preparedSurfaceSnapshot(r.Surfaces())
			r.mu.Lock()
			waiting, queued := len(r.waiting), len(r.queue)
			r.mu.Unlock()
			pending, deltas, err := r.SubmitCommandPrepared(call, snapshot, m.Config, invocationID, projections)
			if err == nil || pending != nil || len(deltas) != 0 {
				t.Fatalf("invalid preparation was admitted: %v, %+v", err, deltas)
			}
			if !reflect.DeepEqual(before, preparedSurfaceSnapshot(r.Surfaces())) {
				t.Fatal("rejected preparation changed surface state")
			}
			r.mu.Lock()
			unchanged := len(r.waiting) == waiting && len(r.queue) == queued
			r.mu.Unlock()
			if !unchanged {
				t.Fatal("rejected preparation allocated a waiter or queue entry")
			}
		})
	}
}

// TestPreparedCommandQueuePressureLeavesProjectionsUntouched holds publication rather than racing a timed callback.
func TestPreparedCommandQueuePressureLeavesProjectionsUntouched(t *testing.T) {
	r, call := preparedCommandFixture(t)
	held := holdCommandAdmission(t, r, false)
	m := r.Manifest()
	var queued []<-chan Result
	full := false
	for range 1024 {
		pending, err := r.Submit("", "test.queue", nil, m.Config)
		if errors.Is(err, ErrQueueFull) {
			full = true
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		queued = append(queued, pending)
	}
	if !full {
		t.Fatal("held actor did not produce queue pressure")
	}
	before := preparedSurfaceSnapshot(r.Surfaces())
	r.mu.Lock()
	waiting := len(r.waiting)
	r.mu.Unlock()
	pending, deltas, err := r.SubmitCommandPrepared(call, map[string]any{}, m.Config, "", []NativeProjection{{Slot: "prompt", Lines: []string{""}}})
	if !errors.Is(err, ErrQueueFull) || pending != nil || len(deltas) != 0 || !reflect.DeepEqual(before, preparedSurfaceSnapshot(r.Surfaces())) {
		t.Fatalf("full queue changed native state: %v", err)
	}
	r.mu.Lock()
	unchanged := len(r.waiting) == waiting && len(r.queue) == len(queued)
	r.mu.Unlock()
	if !unchanged {
		t.Fatal("queue refusal retained a request")
	}
	if err := r.Acknowledge(held.Revision, false); err != nil {
		t.Fatal(err)
	}
	for _, queuedResult := range queued {
		if result := receiveResult(t, queuedResult); result.Err != nil {
			t.Fatal(result.Err)
		}
	}
	pending, _, err = r.SubmitCommandPrepared(call, map[string]any{}, m.Config, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	result := receiveResult(t, pending)
	if result.Err != nil || len(result.Effects) != 1 || result.Effects[0].Argument != "executed" {
		t.Fatalf("queue did not recover after refusal: %+v", result)
	}
}
