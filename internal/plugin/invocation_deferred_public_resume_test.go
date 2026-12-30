package plugin

import (
	"context"
	"strings"
	"testing"
	"time"
)

// TestPublicDeferredResumeRestoresOriginalData retains native input across rejection, unrelated producers and fresh
// workspace dispatch.
func TestPublicDeferredResumeRestoresOriginalData(t *testing.T) {
	r := publicDeferredFixture(t)
	original, start := beginTestInvocation(t, r, `{"array":[],"object":{},"value":null}`)
	decidePublicDeferred(t, r, submitPublicInvocation(t, r, start, map[string]any{"prompt": "old"}), true)
	other, _ := beginTestInvocation(t, r, `null`)
	rejected := submitManagerCommand(t, r, "resume", "")
	decidePublicDeferred(t, r, rejected, false)
	var callback string
	for _, command := range r.Manifest().Commands {
		if command.Name == "resume" {
			callback = command.Callback
		}
	}
	pending, err := r.SubmitWithinInvocation(other.ID, callback, "", nil, r.Manifest().Config)
	if err != nil {
		t.Fatal(err)
	}
	resumed := receiveResult(t, pending)
	decidePublicDeferred(t, r, resumed, true)
	if resumed.Invocation != other.ID || len(resumed.Effects) != 2 || resumed.Effects[0].Name != "schedule.callback" || resumed.Effects[0].Invocation != other.ID {
		t.Fatalf("receipt did not remain under its producing callback: %+v", resumed)
	}
	duplicate := submitManagerCommand(t, r, "resume", "")
	if duplicate.Err != nil || duplicate.Manifest != nil || len(duplicate.Effects) != 1 || duplicate.Effects[0].Argument != "false" {
		t.Fatalf("queued continuation resumed twice: %+v", duplicate)
	}

	handle := resumed.Effects[0].Argument
	pending, err = r.SubmitWithinInvocation(other.ID, handle, "", map[string]any{"prompt": "fresh"}, r.Manifest().Config)
	if err != nil {
		t.Fatal(err)
	}
	completed := receiveResult(t, pending)
	if completed.Err != nil || completed.Invocation != original.ID || len(completed.Effects) != 1 || completed.Effects[0].Invocation != original.ID {
		t.Fatalf("resumed callback lost original native authority: %+v", completed)
	}
	if err := r.CommitInvocation(completed.Effects[0].Data.(InvocationEffect)); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	final, err := original.Next(ctx)
	if err != nil || !final.Final || string(final.Data) != `{"prompt":"fresh"}` || !r.InvocationValid(other.ID) {
		t.Fatalf("resumed reply: %+v, %v", final, err)
	}

	consumed := InvocationStart{ID: strings.Replace(handle, "lua.schedule.", "lua.cleanup.", 1), Delivery: InvocationCleanup}
	result := submitPublicInvocation(t, r, consumed, map[string]any{"prompt": "must not run"})
	if result.Err != nil || len(result.Effects) != 0 {
		t.Fatal("successful resume retained its old cleanup as a finalizer")
	}
}
