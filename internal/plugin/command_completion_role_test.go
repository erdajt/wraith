package plugin

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

// TestCompletionRoleLivesInCallbackIdentifiers keeps the role in the id every retention path already copies.
func TestCompletionRoleLivesInCallbackIdentifiers(t *testing.T) {
	e, r, request := completionActorFixture(t, countingCompleter, "")
	entry, _ := r.Manifest().LookupCommand("probe")
	if !strings.HasPrefix(entry.Complete, "lua.complete.") || !strings.HasPrefix(entry.Binding.Callback, "lua.callback.") {
		t.Fatalf("pair lost its id prefixes: %q, %q", entry.Binding.Callback, entry.Complete)
	}
	if !completerID(entry.Complete) || completerID(entry.Binding.Callback) || request.Binding.Callback != entry.Complete {
		t.Fatal("native binding or predicate disagrees with the registered pair")
	}
	if layer := e.commandLayers["probe"][0].command; layer.Complete != entry.Complete || e.callbackOwners[entry.Complete] != layer.Owner {
		t.Fatal("owner layer does not carry the same private id and owner")
	}
	if callbacks := r.Manifest().Callbacks; !slices.Contains(callbacks, entry.Binding.Callback) || slices.Contains(callbacks, entry.Complete) {
		t.Fatal("public callback list exposed the completer or lost execution")
	}

	for id, want := range map[string]bool{
		"lua.complete.1": true, "lua.complete.": true, "lua.complete.retired": true,
		"lua.complete": false, "Lua.complete.1": false, "lua.callback.1": false, "lua.schedule.1": false, "": false,
	} {
		if completerID(id) != want {
			t.Fatalf("completerID(%q) = %t", id, !want)
		}
	}
}

// TestCompletionRoleRefusesRawSubmission refuses guessed ids at admission, with or without an ambient request.
func TestCompletionRoleRefusesRawSubmission(t *testing.T) {
	e, r, request := completionActorFixture(t, countingCompleter, "")
	ambient, _ := beginTestInvocation(t, r, `{}`)
	call, err := r.BeginInvocation(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	defer call.Close()

	id, config := request.Binding.Callback, e.manifest.Config
	for _, guessed := range []string{id, "lua.complete.retired"} {
		if _, err := r.Submit(guessed, "", nil, config); err == nil || !strings.Contains(err.Error(), "native completion request") {
			t.Fatalf("raw submission of %q was admitted: %v", guessed, err)
		}
		for _, invocation := range []string{ambient.ID, call.ID} {
			if _, err := r.SubmitWithinInvocation(invocation, guessed, "", nil, config); err == nil || !strings.Contains(err.Error(), "native completion request") {
				t.Fatalf("ambient request %s supplied completion authority: %v", invocation, err)
			}
		}
	}
	if len(r.queue) != 0 || len(r.waiting) != 0 || luaCount(e, "completer_runs") != 0 {
		t.Fatal("refused submission queued work or entered lua")
	}

	r.invocations.mu.Lock()
	started := r.invocations.records[call.ID].started
	r.invocations.mu.Unlock()
	if started || !r.InvocationValid(call.ID) || !r.InvocationValid(ambient.ID) {
		t.Fatal("refusal claimed or settled a native request")
	}
}

// TestCompletionRoleIgnoresForgedRequests covers internal requests that never passed admission.
func TestCompletionRoleIgnoresForgedRequests(t *testing.T) {
	e, r, native := completionActorFixture(t, countingCompleter, `
register_pair("second", function() end, function(ctx)
	second_runs = (second_runs or 0) + 1
	wraith.invocation.fail(ctx.invocation.id, "probe")
end)
`)
	entry, _ := r.Manifest().LookupCommand("probe")
	second, _ := r.Manifest().LookupCommand("second")
	ambient, _ := beginTestInvocation(t, r, `{}`)
	call, err := r.BeginInvocation(t.Context(), native)
	if err != nil {
		t.Fatal(err)
	}
	defer call.Close()
	start, err := r.invocations.capture(call.ID)
	if err != nil {
		t.Fatal(err)
	}

	for _, test := range []struct {
		name  string
		forge func(*request)
	}{
		{"ambient only", func(q *request) { q.invocation = nil }},
		{"execute callback", func(q *request) { q.callback = entry.Binding.Callback }},
		{"other completer", func(q *request) { q.callback = second.Complete }},
		{"event", func(q *request) { q.event = "ready" }},
		{"resource", func(q *request) { q.resource = &ResourceEvent{} }},
		{"command", func(q *request) { q.command = &CommandCall{} }},
		{"cleanup", func(q *request) { q.cleanup = "lua.cleanup.forged.1" }},
	} {
		t.Run(test.name, func(t *testing.T) {
			typed := cloneInvocationStart(start)
			forged := request{callback: entry.Complete, data: []byte(`{}`), config: e.manifest.Config, invocation: &typed, invocationID: ambient.ID}
			test.forge(&forged)
			before, functions := e.cloneScheduler(), len(e.functions)
			entered := func() int {
				return luaCount(e, "completer_runs") + luaCount(e, "second_runs") + luaCount(e, "execute_runs")
			}
			runs := entered()

			result := e.invoke(t.Context(), forged)
			if result.Err != nil || result.Manifest != nil || len(result.Effects) != 0 || result.Invocation != ambient.ID {
				t.Fatalf("forged request was not a silent no-op: %+v", result)
			}
			if entered() != runs {
				t.Fatal("forged request entered lua")
			}
			if !r.InvocationValid(call.ID) || !r.InvocationValid(ambient.ID) || !reflect.DeepEqual(e.cloneScheduler(), before) || len(e.functions) != functions {
				t.Fatal("forged request settled or consumed retained work")
			}
		})
	}

	runs := luaCount(e, "completer_runs")
	result := invokeQueued(t, e, r, claimCompletion(t, e, r, nil))
	if result.Err != nil || result.Invocation != call.ID || luaCount(e, "completer_runs") != runs+1 {
		t.Fatalf("refusals consumed the genuine native claim: %+v", result)
	}
	commitCompletionReplies(t, r, result)
	if event := receiveCompletionTerminal(t, call); event.Error != "probe" || !r.InvocationValid(ambient.ID) {
		t.Fatalf("genuine completion did not settle only its own request: %+v", event)
	}
}

// TestCompletionRoleRefusesCommandDispatch keeps a completer out of both command admission paths.
func TestCompletionRoleRefusesCommandDispatch(t *testing.T) {
	e, r, _ := completionActorFixture(t, countingCompleter, "")
	entry, _ := r.Manifest().LookupCommand("probe")
	call := CommandCall{Binding: entry.Binding, TypedName: "probe", Origin: "slash", SourceOrigin: "slash"}
	forged := call
	forged.Binding.Callback = entry.Complete
	if err := forged.Validate(); err != nil {
		t.Fatalf("fixture tested malformed metadata instead of identity: %v", err)
	}

	config, snapshot := e.manifest.Config, map[string]any{}
	if _, err := r.SubmitCommand(forged, snapshot, config, ""); err == nil {
		t.Fatal("command admission accepted a completer binding")
	}
	if _, _, err := r.SubmitCommandPrepared(forged, snapshot, config, "", nil); err == nil {
		t.Fatal("prepared admission accepted a completer binding")
	}
	if len(r.queue) != 0 || len(r.waiting) != 0 {
		t.Fatal("refused command queued work")
	}
	// prepared admission bypasses submit, so the actor guard is the backstop for an internal request.
	if result := e.invoke(t.Context(), request{callback: entry.Complete, command: &forged, data: []byte(`{}`), config: config}); result.Err != nil || len(result.Effects) != 0 || luaCount(e, "completer_runs") != 0 {
		t.Fatalf("actor ran a completer as a command: %+v", result)
	}

	reply, err := r.SubmitCommand(call, snapshot, config, "")
	if err != nil {
		t.Fatal(err)
	}
	if result := invokeQueued(t, e, r, queuedRequest{request: <-r.queue, reply: reply}); result.Err != nil || luaCount(e, "execute_runs") != 1 || luaCount(e, "completer_runs") != 0 {
		t.Fatalf("genuine execution changed: %+v", result)
	}
}

// TestCompletionRoleIgnoresEventsAndDiscards checks the remaining id-carrying host routes.
func TestCompletionRoleIgnoresEventsAndDiscards(t *testing.T) {
	e, r, request := completionActorFixture(t, countingCompleter, `
wraith.events.on("test.completion", function()
	listener_runs = (listener_runs or 0) + 1
end)
`)
	id, listener := request.Binding.Callback, e.events["test.completion"][0]
	reply, err := r.SubmitEvent("test.completion", []string{id, listener}, nil, e.manifest.Config, "")
	if err != nil {
		t.Fatal(err)
	}
	result := invokeQueued(t, e, r, queuedRequest{request: <-r.queue, reply: reply})
	if result.Err != nil || len(e.observerErrors) != 0 || luaCount(e, "listener_runs") != 1 || luaCount(e, "completer_runs") != 0 {
		t.Fatalf("targeted event ran a completer or skipped its listener: %+v", result)
	}

	before := e.cloneScheduler()
	r.DiscardScheduled([]string{id})
	r.discardScheduled(e)
	if len(r.discarded) != 0 || !reflect.DeepEqual(e.cloneScheduler(), before) || e.functions[id] == nil {
		t.Fatal("schedule discard recorded or released a completer")
	}
	runProbeCompletion(t, e, r, request)
	if luaCount(e, "completer_runs") != 1 {
		t.Fatal("completer did not survive the refused routes")
	}
}
