package plugin

import (
	"context"
	"testing"
	"time"

	lua "github.com/yuin/gopher-lua"
)

// deferredActor supplies real admission and publication boundaries without starting a second Lua actor.
func deferredActor(t *testing.T, e *engine) *Runtime {
	t.Helper()
	return &Runtime{
		ctx: t.Context(), manifest: cloneManifest(e.manifest), surfaces: e.surfaces, invocations: e.invocations,
		services: e.services, queue: make(chan request, 128), ack: make(chan publicationDecision, 1),
		pending: map[string]request{}, waiting: map[*completion]struct{}{}, discarded: map[string]bool{},
	}
}

// publishDeferredResult joins the real acceptance barrier before returning ownership of the test VM.
func publishDeferredResult(t *testing.T, e *engine, r *Runtime, accepted bool, pending func()) {
	t.Helper()
	if e.rollback == nil {
		t.Fatal("callback did not stage a registry publication")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	r.mu.Lock()
	previous := r.ctx
	r.ctx = ctx
	r.mu.Unlock()
	r.nextRevision++
	r.pendingRevision = r.nextRevision
	revision := r.nextRevision
	done := make(chan bool, 1)
	go func() { done <- r.publish(e, revision) }()
	joined := false
	defer func() {
		cancel()
		if !joined {
			select {
			case <-done:
			case <-time.After(4 * time.Second):
				t.Error("publication cleanup did not release its actor")
				return
			}
		}
		r.mu.Lock()
		r.ctx = previous
		r.mu.Unlock()
	}()
	if pending != nil {
		pending()
	}
	err := r.Acknowledge(revision, accepted)
	if err != nil {
		cancel()
	}
	select {
	case published := <-done:
		joined = true
		if err != nil || !published {
			t.Fatalf("publication failed: %t %v", published, err)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("publication did not release its actor")
	}
}

// installDeferredTestAdapters exposes private transitions only inside the test VM.
func installDeferredTestAdapters(e *engine) {
	e.L.SetGlobal("hold_private", e.L.NewFunction(func(L *lua.LState) int {
		handle, err := e.stageDeferred(e.invocationID, L.CheckFunction(1), nil)
		if err != nil {
			L.RaiseError("%v", err)
		}
		L.Push(lua.LString(handle))
		return 1
	}))
	for name, transition := range map[string]func(string) (bool, error){"resume_private": e.resumeDeferred, "cancel_private": e.cancelDeferred} {
		e.L.SetGlobal(name, e.L.NewFunction(func(L *lua.LState) int {
			ok, err := transition(L.CheckString(1))
			if err != nil {
				L.RaiseError("%v", err)
			}
			L.Push(lua.LBool(ok))
			return 1
		}))
	}
}

// deferredFunction compiles a returned Lua closure without registering a production test hook.
func deferredFunction(t *testing.T, e *engine, source string) *lua.LFunction {
	t.Helper()
	chunk, err := e.L.LoadString(source)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.L.CallByParam(lua.P{Fn: chunk, NRet: 1, Protect: true}); err != nil {
		t.Fatal(err)
	}
	function, ok := e.L.Get(-1).(*lua.LFunction)
	e.L.Pop(1)
	if !ok {
		t.Fatal("fixture did not return a Lua callback")
	}
	return function
}

// invokeDeferredRequest completes one actual admitted request on its sole test-owned Lua actor.
func invokeDeferredRequest(t *testing.T, e *engine, r *Runtime, callback, invocation string, snapshot any) Result {
	t.Helper()
	var reply <-chan Result
	var err error
	if invocation == "" {
		reply, err = r.Submit(callback, "", snapshot, e.manifest.Config)
	} else {
		reply, err = r.SubmitWithinInvocation(invocation, callback, "", snapshot, e.manifest.Config)
	}
	if err != nil {
		t.Fatal(err)
	}
	req := <-r.queue
	result := e.invoke(t.Context(), req)
	req.reply.resolve(result)
	r.mu.Lock()
	delete(r.waiting, req.reply)
	r.mu.Unlock()
	return receiveResult(t, reply)
}
