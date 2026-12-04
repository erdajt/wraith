package plugin

import (
	"encoding/json"
	"reflect"
	"testing"
)

// TestDeferredDispatchRestoresOriginalAuthority gives the resumed callback fresh workspace and native original data.
func TestDeferredDispatchRestoresOriginalAuthority(t *testing.T) {
	e, original, start := deferredFixture(t)
	r := deferredActor(t, e)
	callback := deferredFunction(t, e, `return function(ctx)
	assert(ctx.prompt == "fresh" and ctx.session.id == "new-session")
	assert(ctx.invocation.name == "deferred" and ctx.invocation.method == "chat")
	assert(wraith.json.encode(ctx.data) == '{"array":[],"object":{},"value":null}')
	wraith.invocation.emit(ctx.invocation.id, { content = "resumed" })
	wraith.notify("owned")
end`)
	id, err := e.stageDeferred(original.ID, callback, nil)
	if err != nil {
		t.Fatal(err)
	}
	producer, err := e.invocations.begin(t.Context(), InvocationRequest{Binding: start.Binding, Data: json.RawMessage(`{"other":true}`)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(producer.Close)
	e.invocationID = producer.ID
	if _, err := e.resumeDeferred(id); err != nil {
		t.Fatal(err)
	}
	if e.effects[0].Invocation != producer.ID {
		t.Fatal("resume changed its producer receipt")
	}
	result := invokeDeferredRequest(t, e, r, id, producer.ID, map[string]any{
		"prompt": "fresh", "session": map[string]any{"id": "new-session"},
		"data": "forged", "invocation": map[string]any{"id": producer.ID, "method": "forged"},
	})
	if result.Err != nil || result.Invocation != original.ID || len(result.Effects) != 2 || !r.InvocationValid(producer.ID) || !r.InvocationValid(original.ID) {
		t.Fatalf("resumed authority: %+v", result)
	}
	for _, effect := range result.Effects {
		if effect.Invocation != original.ID || effect.Owner != e.packages["creator"].owner {
			t.Fatalf("resumed effect lost original identity: %+v", effect)
		}
	}
	if _, exists := e.scheduled[id]; exists || e.generations[original.ID] != 1 {
		t.Fatal("consumed callback retained its slot or lost its live generation")
	}
	duplicate := invokeDeferredRequest(t, e, r, id, producer.ID, nil)
	if duplicate.Err != nil || len(duplicate.Effects) != 0 {
		t.Fatalf("duplicate resumed callback ran: %+v", duplicate)
	}
}

// TestDeferredDispatchRejectsWrongRolesWithoutConsumption protects held work and cleanup obligations.
func TestDeferredDispatchRejectsWrongRolesWithoutConsumption(t *testing.T) {
	for _, kind := range []string{"held", "canceling", "cleanup", "event", "resource", "command", "terminal", "retired"} {
		t.Run(kind, func(t *testing.T) {
			e, call, start := deferredFixture(t)
			producer, err := e.invocations.begin(t.Context(), InvocationRequest{Binding: start.Binding, Data: start.Data})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(producer.Close)
			callback := deferredFunction(t, e, `return function()
	error("must not execute")
end`)
			id, err := e.stageDeferred(call.ID, callback, nil)
			if err != nil {
				t.Fatal(err)
			}
			if kind != "held" {
				if _, err := e.resumeDeferred(id); err != nil {
					t.Fatal(err)
				}
			}
			req := request{callback: id, data: []byte(`{}`), config: e.manifest.Config, invocationID: producer.ID}
			switch kind {
			case "canceling":
				if _, err := e.cancelDeferred(id); err != nil {
					t.Fatal(err)
				}
			case "cleanup":
				entry := e.scheduled[id]
				entry.deferred.phase = deferredCleanup
				e.scheduled[id] = entry
			case "event":
				req.event = "ready"
			case "resource":
				req.resource = &ResourceEvent{}
			case "command":
				req.command = &CommandCall{}
			case "terminal":
				if err := e.invocations.finish(call.ID, nil, nil); err != nil {
					t.Fatal(err)
				}
			case "retired":
				e.surfaces.RevokeOwner(e.owner)
			}
			before := e.cloneScheduler()
			result := e.invoke(t.Context(), req)
			wantInvocation := producer.ID
			if kind == "terminal" || kind == "retired" {
				wantInvocation = call.ID
			}
			if result.Err != nil || result.Manifest != nil || len(result.Effects) != 0 || result.Invocation != wantInvocation || !e.invocations.valid(producer.ID) || !reflect.DeepEqual(e.schedulerState, before) {
				t.Fatalf("non-runnable request changed retained debt: %+v", result)
			}
		})
	}
}

// TestDeferredDispatchIgnoresSuppliedNativeStart checks the private actor boundary against mixed request metadata.
func TestDeferredDispatchIgnoresSuppliedNativeStart(t *testing.T) {
	e, call, _ := deferredFixture(t)
	id, err := e.stageDeferred(call.ID, deferredFunction(t, e, `return function(ctx)
	assert(ctx.invocation.name == "deferred" and ctx.invocation.method == "chat")
	wraith.notify(wraith.json.encode(ctx.data))
end`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.resumeDeferred(id); err != nil {
		t.Fatal(err)
	}
	result := e.invoke(t.Context(), request{callback: id, data: []byte(`{}`), config: e.manifest.Config,
		invocation: &InvocationStart{ID: "forged", Binding: InvocationBinding{Name: "forged"}, Data: json.RawMessage(`"forged"`)}})
	if result.Err != nil || result.Invocation != call.ID || len(result.Effects) != 1 || result.Effects[0].Argument != `{"array":[],"object":{},"value":null}` {
		t.Fatalf("supplied start replaced retained authority: %+v", result)
	}
}
