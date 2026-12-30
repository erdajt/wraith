package plugin

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"
)

// TestNativeCompletionCopiesDetachEveryRecipient preserves original native data through capture and rollback snapshots.
func TestNativeCompletionCopiesDetachEveryRecipient(t *testing.T) {
	e, r, request := nativeCompletionFixture(t)
	want := *request.Completion
	data, err := json.Marshal(want.Query)
	if err != nil {
		t.Fatal(err)
	}
	call, err := r.BeginInvocation(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	defer call.Close()
	request.Completion.Input.Session = "caller changed"
	request.Completion.Query.Argument = "caller changed"
	request.Completion.Binding.Callback = "caller changed"
	start := receiveInvocationNotice(t, r.invocations)
	if start.Completion == nil || *start.Completion != want || string(start.Data) != string(data) {
		t.Fatal("caller mutation changed the queued native notice")
	}
	start.Completion.Callback = "notice changed"
	start.Data[0] = '!'

	captured, err := r.invocations.capture(call.ID)
	if err != nil || captured.Completion == nil || *captured.Completion != want || string(captured.Data) != string(data) {
		t.Fatalf("notice mutation changed retained request: %+v, %v", captured, err)
	}
	captured.Completion.Input.Generation++
	captured.Data[0] = '!'
	claimed, err := r.invocations.claim(call.ID)
	if err != nil || claimed.Completion == nil || *claimed.Completion != want || string(claimed.Data) != string(data) {
		t.Fatalf("capture mutation changed the native claim: %+v, %v", claimed, err)
	}
	claimed.Completion.Query.Line = "claim changed"
	claimed.Data[0] = '!'

	e.invocationID = call.ID
	handle, err := e.stageDeferred(call.ID, deferredFunction(t, e, `return function() end`), nil)
	if err != nil {
		t.Fatal(err)
	}
	snapshot := e.cloneScheduler()
	copy := snapshot.scheduled[handle]
	if copy.deferred.start.Completion == nil || *copy.deferred.start.Completion != want || string(copy.deferred.start.Data) != string(data) {
		t.Fatal("claim mutation changed the captured continuation")
	}
	copy.deferred.start.Completion.Input.Target = "snapshot changed"
	copy.deferred.start.Data[0] = '!'
	if live := e.scheduled[handle].deferred.start; live.Completion == nil || *live.Completion != want || string(live.Data) != string(data) {
		t.Fatal("scheduler snapshot changed its live reservation")
	}
	live := e.scheduled[handle]
	live.deferred.start.Completion.Input.Keys = "reservation changed"
	live.deferred.start.Data[0] = '!'
	final, err := r.invocations.capture(call.ID)
	if err != nil || final.Completion == nil || *final.Completion != want || string(final.Data) != string(data) {
		t.Fatalf("continuation mutation changed native authority: %+v, %v", final, err)
	}
}

// TestNativeCompletionUsesFixedDeadline leaves caller input intact while enforcing the native thirty-second budget.
func TestNativeCompletionUsesFixedDeadline(t *testing.T) {
	for _, timeout := range []time.Duration{0, 30 * time.Second} {
		t.Run(timeout.String(), func(t *testing.T) {
			_, r, request := nativeCompletionFixture(t)
			request.Timeout = timeout
			before, expected := time.Now(), *request.Completion
			call, err := r.BeginInvocation(t.Context(), request)
			after := time.Now()
			if err != nil {
				t.Fatal(err)
			}
			defer call.Close()
			deadline, ok := r.invocations.context(call.ID).Deadline()
			if !ok || deadline.Before(before.Add(30*time.Second)) || deadline.After(after.Add(30*time.Second)) {
				t.Fatalf("completion deadline changed: %v", deadline)
			}
			if request.Timeout != timeout || request.Data != nil || *request.Completion != expected {
				t.Fatal("native admission mutated caller input")
			}
		})
	}
}

// TestNativeCompletionSubmissionIgnoresForgedNoticeData enqueues the stored identity without executing its Lua
// callback.
func TestNativeCompletionSubmissionIgnoresForgedNoticeData(t *testing.T) {
	e, r, request := nativeCompletionFixture(t)
	call, err := r.BeginInvocation(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	defer call.Close()
	start := receiveInvocationNotice(t, r.invocations)
	want, err := r.invocations.capture(call.ID)
	if err != nil {
		t.Fatal(err)
	}
	start.Binding.Callback = request.Completion.Binding.Callback
	start.Completion.Query.Argument = "forged notice"
	start.Data = []byte(`{"forged":true}`)
	reply, err := r.SubmitInvocation(start, nil, e.manifest.Config)
	if err != nil {
		t.Fatal(err)
	}
	queued := <-r.queue
	if queued.invocation == nil || !reflect.DeepEqual(*queued.invocation, want) || queued.callback != request.Binding.Callback {
		t.Fatalf("mutable notice supplied dispatch authority: %+v", queued.invocation)
	}
	queued.reply.resolve(Result{})
	r.mu.Lock()
	delete(r.waiting, queued.reply)
	r.mu.Unlock()
	if result := receiveResult(t, reply); result.Err != nil {
		t.Fatal(result.Err)
	}
}
