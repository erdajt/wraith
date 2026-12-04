package plugin

import (
	"reflect"
	"testing"
)

// TestPreparedCommandPublishesCoherentNativeProjections commits mirrors before their callback can inspect them.
func TestPreparedCommandPublishesCoherentNativeProjections(t *testing.T) {
	r, call := preparedCommandFixture(t)
	held := holdCommandAdmission(t, r, false)
	before := preparedSurfaceSnapshot(r.Surfaces())
	projections := []NativeProjection{
		{Slot: "prompt", Lines: []string{""}},
		{Slot: "conversation", Lines: []string{"current conversation"}},
	}
	snapshot := map[string]any{"prompt": "", "verify": true, "surfaces": "untrusted index"}
	pending, deltas, err := r.SubmitCommandPrepared(call, snapshot, r.Manifest().Config, "", projections)
	if err != nil || pending == nil || len(deltas) != 2 {
		t.Fatalf("prepared command failed: %v, %+v", err, deltas)
	}
	if snapshot["surfaces"] != "untrusted index" {
		t.Fatal("submission changed the caller snapshot")
	}
	for i, delta := range deltas {
		current, err := r.Surfaces().Buffer(delta.Buffer.ID)
		if err != nil || !reflect.DeepEqual(current, *delta.Buffer) || current.Projection != projections[i].Slot {
			t.Fatalf("returned projection differs from committed data: %+v, %v", delta, err)
		}
		if current.Revision != before.buffers[current.ID].Revision+1 || len(current.Spans) != 0 {
			t.Fatal("native update did not advance revision and invalidate decorations")
		}
	}
	if len(deltas[0].ChangedWindows) != 1 || deltas[0].ChangedWindows[0].Cursor != (SurfacePosition{}) {
		t.Fatal("prompt window was not rebased onto the cleared buffer")
	}
	after := preparedSurfaceSnapshot(r.Surfaces())
	if !reflect.DeepEqual(before.owners, after.owners) || !reflect.DeepEqual(before.reserved, after.reserved) || !reflect.DeepEqual(before.regions, after.regions) {
		t.Fatal("native projection commit changed unrelated ownership or reservations")
	}
	for id, buffer := range before.buffers {
		if buffer.Projection == "" && !reflect.DeepEqual(buffer, after.buffers[id]) {
			t.Fatal("native projection commit changed an unrelated plugin buffer")
		}
	}

	projections[0].Lines[0] = "changed caller projection"
	deltas[0].Buffer.Lines[0] = "changed returned delta"
	snapshot["prompt"] = "changed caller snapshot"
	if err := r.Acknowledge(held.Revision, false); err != nil {
		t.Fatal(err)
	}
	result := receiveResult(t, pending)
	if result.Err != nil || len(result.Effects) != 1 || result.Effects[0].Argument != "executed" {
		t.Fatalf("callback did not receive detached committed projections: %+v", result)
	}
	current, err := r.Surfaces().Buffer(deltas[0].Buffer.ID)
	if err != nil || current.Lines[0] != "" {
		t.Fatal("returned or input slices retained access to the live store")
	}
}

// TestPreparedCommandKeepsUnchangedProjectionDecorations avoids invalidating a mirror that already matches.
func TestPreparedCommandKeepsUnchangedProjectionDecorations(t *testing.T) {
	r, call := preparedCommandFixture(t)
	before := preparedSurfaceSnapshot(r.Surfaces())
	pending, deltas, err := r.SubmitCommandPrepared(call, map[string]any{}, r.Manifest().Config, "", []NativeProjection{{Slot: "prompt", Lines: []string{"draft", "second"}}})
	if err != nil || len(deltas) != 1 {
		t.Fatalf("unchanged projection failed: %v", err)
	}
	if result := receiveResult(t, pending); result.Err != nil {
		t.Fatal(result.Err)
	}
	if !reflect.DeepEqual(before, preparedSurfaceSnapshot(r.Surfaces())) || len(deltas[0].Buffer.Spans) != 1 {
		t.Fatal("unchanged native text lost revision, decoration or view state")
	}
}

// TestPreparedCommandRechecksDestinationAfterAdmission rejects replaced callbacks even in managed invocations.
func TestPreparedCommandRechecksDestinationAfterAdmission(t *testing.T) {
	for _, managed := range []bool{false, true} {
		name := "ordinary"
		if managed {
			name = "managed"
		}
		t.Run(name, func(t *testing.T) {
			r, call := preparedCommandFixture(t)
			invocationID := ""
			if managed {
				invocation, _ := beginTestInvocation(t, r, "null")
				invocationID = invocation.ID
			}
			held := holdCommandAdmission(t, r, true)
			pending, _, err := r.SubmitCommandPrepared(call, map[string]any{}, r.Manifest().Config, invocationID, []NativeProjection{{Slot: "prompt", Lines: []string{""}}})
			if err != nil {
				t.Fatal(err)
			}
			if err := r.Acknowledge(held.Revision, true); err != nil {
				t.Fatal(err)
			}
			result := receiveResult(t, pending)
			if result.Err == nil || len(result.Effects) != 0 {
				t.Fatalf("replaced command executed after admission: %+v", result)
			}
			if managed && r.InvocationValid(invocationID) {
				t.Fatal("stale destination retained its managed invocation")
			}
			for _, info := range r.Surfaces().Index().Buffers {
				if info.Projection == "prompt" {
					buffer, err := r.Surfaces().Buffer(info.ID)
					if err != nil || buffer.Lines[0] != "" {
						t.Fatal("asynchronous failure rolled back admitted native text")
					}
				}
			}
		})
	}
}
