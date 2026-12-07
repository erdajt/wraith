package plugin

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// TestPreparedProjectionRejectsInvalidBaselineShapes bounds detached expectations before any native mutation.
func TestPreparedProjectionRejectsInvalidBaselineShapes(t *testing.T) {
	for _, name := range []string{
		"empty id with revision", "empty id with windows", "present id without revision", "long buffer id",
		"zero window revision", "empty window id", "long window id", "too many windows", "wrong slot", "omitted window", "foreign window",
	} {
		t.Run(name, func(t *testing.T) {
			r, call := preparedCommandFixture(t)
			store := r.Surfaces()
			baseline := projectionBaseline(t, store, "prompt")
			switch name {
			case "empty id with revision":
				baseline.BufferID, baseline.Windows = "", nil
			case "empty id with windows":
				baseline.BufferID, baseline.Revision = "", 0
			case "present id without revision":
				baseline.Revision = 0
			case "long buffer id":
				baseline.BufferID = strings.Repeat("x", 257)
			case "zero window revision":
				for id := range baseline.Windows {
					baseline.Windows[id] = 0
				}
			case "empty window id":
				baseline.Windows = map[string]uint64{"": 1}
			case "long window id":
				baseline.Windows = map[string]uint64{strings.Repeat("x", 257): 1}
			case "too many windows":
				baseline.Windows = map[string]uint64{}
				for index := range 65 {
					baseline.Windows[fmt.Sprint(index)] = 1
				}
			case "wrong slot":
				baseline = projectionBaseline(t, store, "conversation")
			case "omitted window":
				baseline.Windows = nil
			case "foreign window":
				other := projectionBaseline(t, store, "conversation")
				id, err := store.Reserve("config", "window")
				if err != nil {
					t.Fatal(err)
				}
				delta, err := store.HostApply(SurfaceMutation{Operation: "window.create", ID: id, Window: &SurfaceWindow{BufferID: other.BufferID}})
				if err != nil {
					t.Fatal(err)
				}
				baseline.Windows = map[string]uint64{id: delta.Window.Revision}
			}
			before := preparedSurfaceSnapshot(store)
			pending, deltas, err := r.SubmitCommandPrepared(call, map[string]any{}, r.Manifest().Config, "", []NativeProjection{{Slot: "prompt", Lines: []string{""}, Baseline: baseline}})
			if err == nil || pending != nil || len(deltas) != 0 {
				t.Fatalf("invalid baseline was admitted: %v", err)
			}
			if !reflect.DeepEqual(before, preparedSurfaceSnapshot(store)) {
				t.Fatal("invalid baseline changed the surface store")
			}
			r.mu.Lock()
			empty := len(r.waiting) == 0 && len(r.queue) == 0
			r.mu.Unlock()
			if !empty {
				t.Fatal("invalid baseline retained a waiter or queued request")
			}
		})
	}
}

// TestPreparedProjectionRequiresExplicitAbsence prevents a newly appeared native mirror from being overwritten.
func TestPreparedProjectionRequiresExplicitAbsence(t *testing.T) {
	for _, state := range []string{"absent", "already present", "appears during encoding"} {
		t.Run(state, func(t *testing.T) {
			r := openTestRuntime(t, `
wraith.commands.create("probe", function()
	wraith.notify("executed")
end)
`)
			m := r.Manifest()
			call := CommandCall{Binding: m.Commands[0].Binding(), TypedName: "probe", Origin: "action", SourceOrigin: "action"}
			store := r.Surfaces()
			if state == "already present" {
				if _, err := store.HostUpsert("prompt", []string{"existing"}, false); err != nil {
					t.Fatal(err)
				}
			}
			expected := preparedSurfaceSnapshot(store)
			var snapshot any = map[string]any{}
			var mutationErr error
			if state == "appears during encoding" {
				snapshot = admissionMutationSnapshot{mutate: func() error {
					_, mutationErr = store.HostUpsert("prompt", []string{"caller created"}, false)
					expected = preparedSurfaceSnapshot(store)
					return mutationErr
				}}
			}
			pending, deltas, err := r.SubmitCommandPrepared(call, snapshot, m.Config, "", []NativeProjection{{Slot: "prompt", Lines: []string{""}, Baseline: &NativeProjectionBaseline{}}})
			if mutationErr != nil {
				t.Fatal(mutationErr)
			}
			if state == "absent" {
				if err != nil || len(deltas) != 1 || deltas[0].Buffer.Lines[0] != "" {
					t.Fatalf("absent native mirror was not created: %v", err)
				}
				result := receiveResult(t, pending)
				if result.Err != nil || len(result.Effects) != 1 || result.Effects[0].Argument != "executed" {
					t.Fatalf("valid initial projection did not execute: %+v", result)
				}
				return
			}
			if err == nil || pending != nil || len(deltas) != 0 || !reflect.DeepEqual(expected, preparedSurfaceSnapshot(store)) {
				t.Fatalf("existing native mirror was overwritten: %v", err)
			}
		})
	}
}

// TestPreparedProjectionAcceptsMaximumWindowBaseline admits the complete supported set of real native views.
func TestPreparedProjectionAcceptsMaximumWindowBaseline(t *testing.T) {
	r, call := preparedCommandFixture(t)
	store := r.Surfaces()
	baseline := projectionBaseline(t, store, "prompt")
	for range 63 {
		id, err := store.Reserve("config", "window")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.HostApply(SurfaceMutation{Operation: "window.create", ID: id, Window: &SurfaceWindow{BufferID: baseline.BufferID}}); err != nil {
			t.Fatal(err)
		}
	}
	baseline = projectionBaseline(t, store, "prompt")
	if len(baseline.Windows) != 64 {
		t.Fatal("fixture did not create the complete window boundary")
	}
	pending, deltas, err := r.SubmitCommandPrepared(call, map[string]any{}, r.Manifest().Config, "", []NativeProjection{{Slot: "prompt", Lines: []string{""}, Baseline: baseline}})
	if err != nil || len(deltas) != 1 {
		t.Fatalf("maximum native window baseline was rejected: %v", err)
	}
	if result := receiveResult(t, pending); result.Err != nil {
		t.Fatal(result.Err)
	}
}
