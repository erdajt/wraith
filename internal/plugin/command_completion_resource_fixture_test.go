package plugin

import (
	"testing"

	"github.com/erdajt/wraith/internal/config"
)

// resumingCompleter holds its request and lets the installed reply script decide how the continuation settles it.
const resumingCompleter = `function(ctx)
	completer_runs = (completer_runs or 0) + 1
	held_handle = wraith.invocation.defer(ctx.invocation.id, function(next)
		continuation_runs = (continuation_runs or 0) + 1
		return reply_script(next)
	end, {
		cleanup = function(reason)
			cleanup_reasons = (cleanup_reasons or "") .. reason .. ";"
		end,
	})
end`

// completionEngine loads an engine whose host offers exactly the given actions.
func completionEngine(t *testing.T, actions []string) *engine {
	t.Helper()
	e, err := load(t.Context(), t.TempDir(), config.Default(), actions)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(e.L.Close)
	t.Cleanup(e.services.close)
	t.Cleanup(e.surfaces.close)
	t.Cleanup(e.invocations.close)
	e.L.SetContext(t.Context())
	return e
}

// setLuaScript compiles statements into a global function whose argument is named ctx.
// the body is compiled, not run, so no Lua executes outside the actor's own callback.
func setLuaScript(t *testing.T, e *engine, name, body string) {
	t.Helper()
	script, err := e.L.LoadString("local ctx = ...\n" + body)
	if err != nil {
		t.Fatal(err)
	}
	e.L.SetGlobal(name, script)
}

// stagedArguments lists the arguments of every staged effect with the given name, in order.
func stagedArguments(result Result, name string) []string {
	var arguments []string
	for _, effect := range result.Effects {
		if effect.Name == name {
			arguments = append(arguments, effect.Argument)
		}
	}
	return arguments
}

// stagedNames lists staged effect names in order, leaving native replies to completionReplies.
func stagedNames(result Result) []string {
	var names []string
	for _, effect := range result.Effects {
		if effect.Name != "invocation.reply" {
			names = append(names, effect.Name)
		}
	}
	return names
}

// deliverResource plays the host for one staged resource: activate it, take its next event and run the callback.
func deliverResource(t *testing.T, e *engine, r *Runtime, id string, snapshot any) Result {
	t.Helper()
	if err := r.Activate([]string{id}); err != nil {
		t.Fatal(err)
	}
	event := receiveResource(t, r)
	if event.ID != id {
		t.Fatalf("resource %s reported for %s", event.ID, id)
	}
	reply, err := r.SubmitResource(event, snapshot, e.manifest.Config)
	if err != nil {
		t.Fatal(err)
	}
	return invokeQueued(t, e, r, queuedRequest{request: <-r.queue, reply: reply})
}

// drainCompletionCleanup runs the maintenance serve would run and dispatches the one cleanup notice it issues.
// afterwards no notice is pending and the scheduler holds no deferred entry.
func drainCompletionCleanup(t *testing.T, e *engine, r *Runtime) Result {
	t.Helper()
	r.discardScheduled(e)
	e.maintainDeferred()
	notice := receiveInvocationNotice(t, r.invocations)
	if notice.Delivery != InvocationCleanup || e.scheduled[notice.ID].deferred.phase != deferredCleanup {
		t.Fatalf("maintenance did not issue cleanup for a scheduler entry: %+v", notice)
	}
	result := invokeCleanupNotice(t, e, r, notice, nil, nil)
	r.invocations.mu.Lock()
	pending := len(r.invocations.startQueue)
	r.invocations.mu.Unlock()
	for id, call := range e.scheduled {
		if call.deferred.phase != deferredNone {
			t.Fatalf("cleanup dispatch left deferred entry %s", id)
		}
	}
	if result.Err != nil || pending != 0 {
		t.Fatalf("cleanup dispatch failed or left a notice: %+v, %d pending", result, pending)
	}
	return result
}
