package plugin

import (
	"encoding/json"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type admissionReadSnapshot struct {
	runtime *Runtime
	calls   *atomic.Int32
}

// MarshalJSON verifies caller encoding can reenter runtime and surface reads.
func (s admissionReadSnapshot) MarshalJSON() ([]byte, error) {
	s.calls.Add(1)
	_ = s.runtime.Manifest()
	_ = s.runtime.Surfaces().Index()
	return []byte(`{"prompt":"","number":9007199254740993}`), nil
}

// TestPreparedCommandEncodesCallerDataOutsideLocks permits reentrant snapshot readers without deadlocking admission.
func TestPreparedCommandEncodesCallerDataOutsideLocks(t *testing.T) {
	r, call := preparedCommandFixture(t)
	held := holdCommandAdmission(t, r, false)
	m := r.Manifest()
	var calls atomic.Int32
	type submission struct {
		pending <-chan Result
		err     error
	}
	finished := make(chan submission, 1)
	go func() {
		pending, _, err := r.SubmitCommandPrepared(call, admissionReadSnapshot{r, &calls}, m.Config, "", nil)
		finished <- submission{pending, err}
	}()
	var admitted submission
	select {
	case admitted = <-finished:
	case <-time.After(3 * time.Second):
		t.Fatal("snapshot encoding deadlocked on a runtime or surface read")
	}
	if admitted.err != nil || admitted.pending == nil || calls.Load() != 1 {
		t.Fatalf("snapshot encoding was repeated or rejected: calls=%d, error=%v", calls.Load(), admitted.err)
	}
	r.mu.Lock()
	queued := <-r.queue
	data := string(queued.data)
	r.queue <- queued
	r.mu.Unlock()
	if !strings.Contains(data, `"number":9007199254740993`) {
		t.Fatal("prepared encoding changed an already detached JSON number")
	}
	if err := r.Acknowledge(held.Revision, false); err != nil {
		t.Fatal(err)
	}
	if result := receiveResult(t, admitted.pending); result.Err != nil {
		t.Fatal(result.Err)
	}
}

// TestPreparedCommandChecksFinalSnapshotSize rejects an envelope that grows beyond its cap after projection staging.
func TestPreparedCommandChecksFinalSnapshotSize(t *testing.T) {
	r := openTestRuntime(t, `
wraith.commands.create("probe", function()
	wraith.notify("executed")
end)
`)
	m := r.Manifest()
	call := CommandCall{Binding: m.Commands[0].Binding(), TypedName: "probe", Origin: "action", SourceOrigin: "action"}
	snapshot := map[string]any{"padding": strings.Repeat("x", (1<<20)-100)}
	encoded, err := json.Marshal(snapshot)
	if err != nil || len(encoded) >= 1<<20 {
		t.Fatalf("test snapshot must fit before projection insertion: %d, %v", len(encoded), err)
	}
	before := preparedSurfaceSnapshot(r.Surfaces())
	pending, deltas, err := r.SubmitCommandPrepared(call, snapshot, m.Config, "", []NativeProjection{
		{Slot: "prompt", Lines: []string{""}},
		{Slot: "conversation", Lines: []string{"context"}},
	})
	if err == nil || !strings.Contains(err.Error(), "snapshot") || pending != nil || len(deltas) != 0 {
		t.Fatalf("oversized final envelope was admitted: %v", err)
	}
	if !reflect.DeepEqual(before, preparedSurfaceSnapshot(r.Surfaces())) || len(r.Surfaces().Index().Buffers) != 0 {
		t.Fatal("failed final encoding committed native ids or projections")
	}
	r.mu.Lock()
	empty := len(r.waiting) == 0 && len(r.queue) == 0
	r.mu.Unlock()
	if !empty {
		t.Fatal("failed final encoding retained a waiter or queue entry")
	}
	pending, _, err = r.SubmitCommandPrepared(call, map[string]any{}, m.Config, "", []NativeProjection{{Slot: "prompt"}})
	if err != nil {
		t.Fatal(err)
	}
	result := receiveResult(t, pending)
	if result.Err != nil || len(result.Effects) != 1 || result.Effects[0].Argument != "executed" {
		t.Fatalf("valid command failed after rejected encoding: %+v", result)
	}
}
