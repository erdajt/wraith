package plugin

import (
	"fmt"
	"sync"
	"testing"
)

// TestPreparedCommandsPreserveConcurrentSurfaceWrites serializes commits without losing unrelated reservations or
// mirror updates.
func TestPreparedCommandsPreserveConcurrentSurfaceWrites(t *testing.T) {
	r, call := preparedCommandFixture(t)
	c := r.Manifest().Config
	type submission struct {
		reserved string
		pending  <-chan Result
		deltas   []SurfaceDelta
		err      error
	}
	results := make(chan submission, 16)
	start := make(chan struct{})
	var workers sync.WaitGroup
	for index := range 16 {
		workers.Go(func() {
			<-start
			id, err := r.Surfaces().Reserve("config", "buffer")
			if err != nil {
				results <- submission{err: err}
				return
			}
			if _, err := r.Surfaces().HostUpsert("conversation", []string{"concurrent conversation"}, false); err != nil {
				results <- submission{err: err}
				return
			}
			pending, deltas, err := r.SubmitCommandPrepared(call, map[string]any{}, c, "", []NativeProjection{{Slot: "prompt", Lines: []string{fmt.Sprint(index)}}})
			results <- submission{id, pending, deltas, err}
		})
	}
	close(start)
	workers.Wait()
	close(results)
	revisions := map[uint64]bool{}
	store := preparedSurfaceSnapshot(r.Surfaces())
	for result := range results {
		if result.err != nil || len(result.deltas) != 1 {
			t.Fatalf("concurrent preparation failed: %v", result.err)
		}
		if _, ok := store.reserved[result.reserved]; !ok {
			t.Fatal("native commit lost a concurrent reservation")
		}
		revision := result.deltas[0].Buffer.Revision
		if revisions[revision] {
			t.Fatal("concurrent native commits reused a buffer revision")
		}
		revisions[revision] = true
		if completed := receiveResult(t, result.pending); completed.Err != nil {
			t.Fatal(completed.Err)
		}
	}
	if len(revisions) != 16 || len(store.reserved) != 17 {
		t.Fatal("concurrent admission lost a committed request or reservation")
	}
	for _, buffer := range store.buffers {
		if buffer.Projection == "conversation" && buffer.Lines[0] != "concurrent conversation" {
			t.Fatal("prepared command replaced an unrelated native update")
		}
	}
}

// TestPreparedCommandCancellationCompletesAcceptedWaiters releases queued work when a held runtime closes.
func TestPreparedCommandCancellationCompletesAcceptedWaiters(t *testing.T) {
	r, call := preparedCommandFixture(t)
	_ = holdCommandAdmission(t, r, false)
	pending, deltas, err := r.SubmitCommandPrepared(call, map[string]any{}, r.Manifest().Config, "", []NativeProjection{{Slot: "prompt", Lines: []string{""}}})
	if err != nil || pending == nil || len(deltas) != 1 {
		t.Fatalf("command was not admitted before cancellation: %v", err)
	}
	buffer, err := r.Surfaces().Buffer(deltas[0].Buffer.ID)
	if err != nil || buffer.Lines[0] != "" {
		t.Fatal("accepted projection was not committed before shutdown")
	}
	r.Close()
	result := receiveResult(t, pending)
	if result.Err == nil || len(result.Effects) != 0 {
		t.Fatalf("closed runtime executed a queued command: %+v", result)
	}
}
