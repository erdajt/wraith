package plugin

import (
	"context"
	"testing"

	lua "github.com/yuin/gopher-lua"
)

// TestDeferredFailureConsumesOnlyOriginalWork attaches cancellation and failure to the held request.
func TestDeferredFailureConsumesOnlyOriginalWork(t *testing.T) {
	for _, failure := range []string{"error", "cancellation", "timeout", "recapture"} {
		t.Run(failure, func(t *testing.T) {
			e, original, start := deferredFixture(t)
			installDeferredTestAdapters(e)
			r := deferredActor(t, e)
			producer, err := e.invocations.begin(t.Context(), InvocationRequest{Binding: start.Binding, Data: start.Data})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(producer.Close)
			e.L.SetGlobal("cancel_original", e.L.NewFunction(func(*lua.LState) int {
				if err := e.invocations.finish(original.ID, nil, context.Canceled); err != nil {
					t.Error(err)
				}
				return 0
			}))
			source := `return function()
	error("resumed failure")
end`
			if failure == "cancellation" {
				source = `return function()
	cancel_original()
	while true do
	end
end`
			} else if failure == "recapture" {
				source = `return function()
	hold_private(function() end)
	error("failed recapture")
end`
			} else if failure == "timeout" {
				source = `return function()
	while true do
	end
end`
			}
			id, err := e.stageDeferred(original.ID, deferredFunction(t, e, source), nil)
			if err != nil {
				t.Fatal(err)
			}
			e.invocationID = producer.ID
			if _, err := e.resumeDeferred(id); err != nil {
				t.Fatal(err)
			}
			result := invokeDeferredRequest(t, e, r, id, producer.ID, nil)
			if result.Err == nil || result.Invocation != original.ID || r.InvocationValid(original.ID) || !r.InvocationValid(producer.ID) {
				t.Fatalf("failure used producer authority: %+v", result)
			}
			if failure == "cancellation" && e.L.Context().Err() != context.Canceled {
				t.Fatalf("original cancellation did not reach the callback: %v", e.L.Context().Err())
			}
			if failure == "timeout" && e.L.Context().Err() != context.DeadlineExceeded {
				t.Fatalf("resumed callback bypassed its execution deadline: %v", e.L.Context().Err())
			}
			if _, exists := e.scheduled[id]; exists || result.Manifest != nil || len(result.Effects) != 0 {
				t.Fatalf("failure resurrected consumed work: %+v", result)
			}
			if len(e.scheduled) != 0 || e.generations[original.ID] != 1 {
				t.Fatal("failed callback kept a new capture or corrupted the consumed generation")
			}
		})
	}
}

// TestDeferredRecapturePublicationDoesNotRestorePredecessor rolls back only the new lifetime.
func TestDeferredRecapturePublicationDoesNotRestorePredecessor(t *testing.T) {
	for _, accepted := range []bool{false, true} {
		t.Run(map[bool]string{false: "rejected", true: "accepted"}[accepted], func(t *testing.T) {
			e, call, _ := deferredFixture(t)
			installDeferredTestAdapters(e)
			r := deferredActor(t, e)
			id, err := e.stageDeferred(call.ID, deferredFunction(t, e, `return function(ctx)
	wraith.invocation.emit(ctx.invocation.id, { content = "continuing" })
	new_handle = hold_private(function() end)
end`), nil)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := e.resumeDeferred(id); err != nil {
				t.Fatal(err)
			}
			result := invokeDeferredRequest(t, e, r, id, call.ID, nil)
			if result.Err != nil || result.Manifest == nil || len(result.Effects) != 1 || result.Effects[0].Name != "invocation.reply" {
				t.Fatalf("recapture: %+v", result)
			}
			reply, ok := result.Effects[0].Data.(InvocationEffect)
			if !ok || reply.Kind != "emit" || reply.ID != call.ID {
				t.Fatalf("allowed stream reply changed during recapture: %+v", result)
			}
			next := e.L.GetGlobal("new_handle").String()
			publishDeferredResult(t, e, r, accepted, nil)
			_, oldExists := e.scheduled[id]
			_, newExists := e.scheduled[next]
			wantCount := uint8(1)
			if accepted {
				wantCount = 2
			}
			if id == next || oldExists || newExists != accepted || e.generations[call.ID] != wantCount || !r.InvocationValid(call.ID) {
				t.Fatal("recapture publication restored consumed identity or lost live accounting")
			}
		})
	}
}
