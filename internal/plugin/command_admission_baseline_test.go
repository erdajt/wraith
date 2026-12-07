package plugin

import (
	"reflect"
	"testing"
)

type admissionMutationSnapshot struct{ mutate func() error }

// MarshalJSON applies a caller-owned mutation before the prepared transaction acquires its locks.
func (s admissionMutationSnapshot) MarshalJSON() ([]byte, error) {
	if err := s.mutate(); err != nil {
		return nil, err
	}
	return []byte(`{}`), nil
}

// projectionBaseline captures the complete visible window set for one existing native buffer.
func projectionBaseline(t *testing.T, store *SurfaceStore, slot string) *NativeProjectionBaseline {
	t.Helper()
	index := store.Index()
	baseline := &NativeProjectionBaseline{Windows: map[string]uint64{}}
	for _, buffer := range index.Buffers {
		if buffer.Projection == slot {
			baseline.BufferID, baseline.Revision = buffer.ID, buffer.Revision
		}
	}
	if baseline.BufferID == "" {
		t.Fatalf("native %s projection is missing", slot)
	}
	for _, window := range index.Windows {
		if window.BufferID == baseline.BufferID {
			baseline.Windows[window.ID] = window.Revision
		}
	}
	return baseline
}

// TestPreparedProjectionRejectsChangedBaseline checks the live store after caller encoding has completed.
func TestPreparedProjectionRejectsChangedBaseline(t *testing.T) {
	for _, change := range []string{"text", "rewrite buffer expectation", "cursor", "rewrite expectation", "add window", "remove window", "rebind window"} {
		t.Run(change, func(t *testing.T) {
			r, call := preparedCommandFixture(t)
			store := r.Surfaces()
			baseline := projectionBaseline(t, store, "prompt")
			var expected *SurfaceStore
			var mutationErr error
			snapshot := admissionMutationSnapshot{mutate: func() error {
				var err error
				window := store.Index().Windows[0]
				switch change {
				case "text", "rewrite buffer expectation":
					lines := []string{"caller changed text"}
					if change == "rewrite buffer expectation" {
						lines = []string{"draft", "second", "appended"}
					}
					var delta SurfaceDelta
					delta, err = store.HostUpsert("prompt", lines, false)
					if err == nil && change == "rewrite buffer expectation" {
						baseline.Revision = delta.Buffer.Revision
					}
				case "cursor", "rewrite expectation":
					window.Cursor.Column = 1
					var delta SurfaceDelta
					delta, err = store.HostApply(SurfaceMutation{Operation: "window.configure", ID: window.ID, Expected: window.Revision, Window: &window})
					if err == nil && change == "rewrite expectation" {
						baseline.Windows[window.ID] = delta.Window.Revision
					}
				case "add window":
					var id string
					id, err = store.Reserve("config", "window")
					if err == nil {
						_, err = store.HostApply(SurfaceMutation{Operation: "window.create", ID: id, Window: &SurfaceWindow{BufferID: baseline.BufferID}})
					}
				case "remove window":
					_, err = store.HostApply(SurfaceMutation{Operation: "window.delete", ID: window.ID, Expected: window.Revision})
				case "rebind window":
					window.BufferID = projectionBaseline(t, store, "conversation").BufferID
					window.Cursor = SurfacePosition{}
					_, err = store.HostApply(SurfaceMutation{Operation: "window.configure", ID: window.ID, Expected: window.Revision, Window: &window})
				}
				expected = preparedSurfaceSnapshot(store)
				mutationErr = err
				return err
			}}
			pending, deltas, err := r.SubmitCommandPrepared(call, snapshot, r.Manifest().Config, "", []NativeProjection{{Slot: "prompt", Lines: []string{""}, Baseline: baseline}})
			if mutationErr != nil {
				t.Fatalf("caller mutation failed before baseline validation: %v", mutationErr)
			}
			if err == nil || pending != nil || len(deltas) != 0 || expected == nil {
				t.Fatalf("changed baseline was admitted or never checked: %v", err)
			}
			if change == "rewrite buffer expectation" {
				for id, revision := range baseline.Windows {
					if expected.windows[id].Revision != revision {
						t.Fatal("scalar detachment fixture also changed the window baseline")
					}
				}
			}
			if !reflect.DeepEqual(expected, preparedSurfaceSnapshot(store)) {
				t.Fatal("refused publication changed or rolled back the caller's authorized mutation")
			}
			r.mu.Lock()
			empty := len(r.waiting) == 0 && len(r.queue) == 0
			r.mu.Unlock()
			if !empty {
				t.Fatal("changed baseline retained a waiter or queued request")
			}
		})
	}
}

// TestPreparedProjectionIgnoresUnrelatedWindowChanges bounds baseline ownership to the selected native buffer.
func TestPreparedProjectionIgnoresUnrelatedWindowChanges(t *testing.T) {
	r, call := preparedCommandFixture(t)
	store := r.Surfaces()
	baseline := projectionBaseline(t, store, "prompt")
	other := projectionBaseline(t, store, "conversation")
	id, err := store.Reserve("config", "window")
	if err != nil {
		t.Fatal(err)
	}
	delta, err := store.HostApply(SurfaceMutation{Operation: "window.create", ID: id, Window: &SurfaceWindow{BufferID: other.BufferID, Cursor: SurfacePosition{Column: 2}}})
	if err != nil {
		t.Fatal(err)
	}
	pending, deltas, err := r.SubmitCommandPrepared(call, map[string]any{}, r.Manifest().Config, "", []NativeProjection{{Slot: "prompt", Lines: []string{""}, Baseline: baseline}})
	if err != nil || len(deltas) != 1 {
		t.Fatalf("unrelated window blocked valid native preparation: %v", err)
	}
	if result := receiveResult(t, pending); result.Err != nil {
		t.Fatal(result.Err)
	}
	window, err := store.Window(id)
	if err != nil || window != *delta.Window {
		t.Fatal("native update changed an unrelated window")
	}
}
