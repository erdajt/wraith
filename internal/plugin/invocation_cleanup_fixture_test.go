package plugin

import (
	"context"
	"testing"
)

// cleanupFixture converts a real native request on the private test actor without exposing a Lua API.
func cleanupFixture(t *testing.T, source string) (*engine, *Runtime, *Invocation, InvocationStart) {
	t.Helper()
	e, call, _ := deferredFixture(t)
	r := deferredActor(t, e)
	callback := deferredFunction(t, e, `return function()
	error("original continuation must not execute")
end`)
	if _, err := e.stageDeferred(call.ID, callback, deferredFunction(t, e, source)); err != nil {
		t.Fatal(err)
	}
	if err := e.invocations.finish(call.ID, nil, context.Canceled); err != nil {
		t.Fatal(err)
	}
	e.maintainDeferred()
	start := receiveInvocationNotice(t, e.invocations)
	if start.Delivery != InvocationCleanup {
		t.Fatalf("fixture did not issue native cleanup: %+v", start)
	}
	return e, r, call, start
}

// invokeCleanupNotice exercises actual typed admission followed by the sole test-owned actor.
func invokeCleanupNotice(t *testing.T, e *engine, r *Runtime, start InvocationStart, snapshot any, alter func(*request)) Result {
	t.Helper()
	reply, err := r.SubmitInvocation(start, snapshot, e.manifest.Config)
	if err != nil {
		t.Fatal(err)
	}
	req := <-r.queue
	if alter != nil {
		alter(&req)
	}
	result := e.invoke(t.Context(), req)
	req.reply.resolve(result)
	r.mu.Lock()
	delete(r.waiting, req.reply)
	r.mu.Unlock()
	return receiveResult(t, reply)
}
