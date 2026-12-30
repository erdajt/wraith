package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

// TestPublicDeferredCleanupArrivesWhileServeIsIdle proves native settlement wakes the actual actor without another
// callback.
func TestPublicDeferredCleanupArrivesWhileServeIsIdle(t *testing.T) {
	for _, reason := range []string{"completed", "canceled", "failed", "released", "expired"} {
		t.Run(reason, func(t *testing.T) {
			r := publicDeferredFixture(t)
			definition := r.Manifest().Providers[0]
			request := InvocationRequest{
				Binding: InvocationBinding{"provider", definition.Name, "chat", definition.Owner, definition.Lease, definition.Chat, definition.Revision},
				Data:    json.RawMessage(`{"array":[],"object":{},"value":null}`),
			}
			if reason == "expired" {
				request.Timeout = 500 * time.Millisecond
			}
			call, err := r.BeginInvocation(t.Context(), request)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(call.Close)
			var start InvocationStart
			select {
			case start = <-r.InvocationStarts():
			case <-time.After(3 * time.Second):
				t.Fatal("provider start was not delivered")
			}
			birth := submitPublicInvocation(t, r, start, nil)
			decidePublicDeferred(t, r, birth, true)
			if !r.InvocationValid(call.ID) {
				t.Fatal("request ended before its accepted capture")
			}

			switch reason {
			case "completed":
				err = r.CommitInvocation(InvocationEffect{ID: call.ID, Kind: "finish", Data: json.RawMessage(`{}`)})
			case "canceled":
				r.AbortInvocation(call.ID, context.Canceled)
			case "failed":
				r.AbortInvocation(call.ID, errors.New("native work failed"))
			case "released":
				call.Close()
			}
			if err != nil {
				t.Fatal(err)
			}
			notice := receivePublicCleanup(t, r)
			result := submitPublicInvocation(t, r, notice, map[string]any{"prompt": "fresh cleanup", "invocation": map[string]any{"id": call.ID}})
			if result.Err != nil || result.Invocation != "" || len(result.Effects) != 1 || result.Effects[0].Argument != reason+":1:fresh cleanup" || result.Effects[0].Invocation != "" {
				t.Fatalf("idle cleanup lost its reason, workspace or ownership: %+v", result)
			}
			duplicate := submitPublicInvocation(t, r, notice, nil)
			if duplicate.Err != nil || duplicate.Manifest != nil || len(duplicate.Effects) != 0 {
				t.Fatalf("duplicate cleanup entered Lua: %+v", duplicate)
			}
		})
	}
}

// TestPublicDiscardedResumeWakesIdleCleanup delivers abandoned continuation cleanup without a following command.
func TestPublicDiscardedResumeWakesIdleCleanup(t *testing.T) {
	r := publicDeferredFixture(t)
	original, start := beginTestInvocation(t, r, `{"array":[],"object":{},"value":null}`)
	decidePublicDeferred(t, r, submitPublicInvocation(t, r, start, nil), true)
	other, _ := beginTestInvocation(t, r, `null`)
	resumed := submitManagerCommand(t, r, "resume", "")
	decidePublicDeferred(t, r, resumed, true)
	if len(resumed.Effects) != 2 || resumed.Effects[0].Name != "schedule.callback" {
		t.Fatalf("resume did not return a runnable receipt: %+v", resumed)
	}

	r.DiscardScheduled([]string{resumed.Effects[0].Argument})
	notice := receivePublicCleanup(t, r)
	result := submitPublicInvocation(t, r, notice, map[string]any{"prompt": "after discard"})
	if result.Err != nil || len(result.Effects) != 1 || result.Effects[0].Argument != "canceled:1:after discard" {
		t.Fatalf("discard did not deliver cleanup while idle: %+v", result)
	}
	if r.InvocationValid(original.ID) || !r.InvocationValid(other.ID) {
		t.Fatal("discard settled the wrong native request")
	}
}
