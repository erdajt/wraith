package plugin

import (
	"context"
	"fmt"
	"testing"

	lua "github.com/yuin/gopher-lua"
)

// TestDeferredPublicationCommitsOnlyAcceptedTransitions uses real acknowledgments and native cancellation.
func TestDeferredPublicationCommitsOnlyAcceptedTransitions(t *testing.T) {
	for _, operation := range []string{"birth", "resume", "cancel"} {
		for _, accepted := range []bool{false, true} {
			for _, canceled := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/accept=%t/cancel=%t", operation, accepted, canceled), func(t *testing.T) {
					e, original, start := deferredFixture(t)
					installDeferredTestAdapters(e)
					producer, err := e.invocations.begin(t.Context(), InvocationRequest{Binding: start.Binding, Data: start.Data})
					if err != nil {
						t.Fatal(err)
					}
					t.Cleanup(producer.Close)
					invocation := producer.ID
					body := "target_handle = hold_private(function() end)"
					if operation == "birth" {
						invocation = original.ID
					} else {
						id, err := e.stageDeferred(original.ID, e.L.NewFunction(func(*lua.LState) int { return 0 }), nil)
						if err != nil {
							t.Fatal(err)
						}
						e.L.SetGlobal("target_handle", lua.LString(id))
						body = "assert(" + operation + "_private(target_handle))\nwraith.invocation.finish(ctx.invocation.id, {})"
					}
					callback := e.callback(e.L, deferredFunction(t, e, "return function(ctx)\n"+body+"\nend"))
					r := deferredActor(t, e)
					result := invokeDeferredRequest(t, e, r, callback, invocation, nil)
					if result.Err != nil || result.Manifest == nil || !r.InvocationValid(original.ID) {
						t.Fatalf("transition escaped staging: %+v", result)
					}
					if operation != "birth" {
						if len(result.Effects) == 0 {
							t.Fatal("unrelated producer terminal reply was discarded")
						}
						reply, ok := result.Effects[len(result.Effects)-1].Data.(InvocationEffect)
						if !ok || reply.Kind != "finish" || reply.ID != producer.ID {
							t.Fatalf("unrelated producer terminal reply was lost: %+v", result)
						}
					}
					id := e.L.GetGlobal("target_handle").String()
					publishDeferredResult(t, e, r, accepted, func() {
						if !r.InvocationValid(original.ID) || !r.InvocationValid(producer.ID) {
							t.Error("native authority changed before acknowledgment")
						}
						if canceled {
							r.AbortInvocation(original.ID, context.Canceled)
						}
					})
					wantLive := !canceled && !(operation == "cancel" && accepted)
					if r.InvocationValid(original.ID) != wantLive || !r.InvocationValid(producer.ID) {
						t.Fatal("publication reversed native cancellation or settled the producer")
					}
					entry, exists := e.scheduled[id]
					if operation == "birth" && !accepted {
						if exists || e.generations[original.ID] != 0 {
							t.Fatal("rejected birth retained a cleanup obligation")
						}
						return
					}
					phase := deferredHeld
					if accepted && operation == "resume" {
						phase = deferredQueued
					} else if accepted && operation == "cancel" {
						phase = deferredCanceling
					}
					if !exists || entry.deferred.phase != phase || entry.deferred.start.ID != original.ID || e.generations[original.ID] != 1 {
						t.Fatal("publication lost the selected scheduler state or cleanup debt")
					}
				})
			}
		}
	}
}
