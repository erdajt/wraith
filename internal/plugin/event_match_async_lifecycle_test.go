package plugin

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

// TestAsyncEventMatcherLeavesObserverWorkBounded stages maximum requests before matching outside Lua.
func TestAsyncEventMatcherLeavesObserverWorkBounded(t *testing.T) {
	for _, test := range []struct {
		name    string
		pattern string
		count   int
	}{
		{"maximum batch", strings.Repeat("*a", 63) + "*b", 512},
		{"maximum pattern", strings.Repeat("*a", 511) + "*b", 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			r := openTestRuntime(t, fmt.Sprintf(`local patterns = {}
for index = 1, %d do
	patterns[index] = %q
end
wraith.events.on("test.match", function(ctx)
	wraith.events.match_async(patterns, ctx.match, function(result)
		assert(result.data.state == "completed" and #result.data.result.matches == #patterns)
		wraith.notify("complete")
	end)
end)
wraith.commands.create("ping", function()
	wraith.notify("pong")
end)`, test.count, test.pattern))
			m := r.Manifest()
			pending, err := r.Submit("", "test.match", map[string]any{"match": strings.Repeat("a", 4096)}, m.Config)
			if err != nil {
				t.Fatal(err)
			}
			result := receiveResult(t, pending)
			if result.Err != nil || len(r.Diagnostics()) != 0 || len(result.Effects) != 1 || result.Effects[0].Name != "resource.activate" {
				t.Fatalf("observer did not stage bounded work: %+v, %v", result, r.Diagnostics())
			}
			id := result.Effects[0].Argument
			started, release := make(chan struct{}), make(chan struct{})
			r.services.mu.Lock()
			original := r.services.records[id].work
			r.services.records[id].work = func(ctx context.Context, sink *resourceSink) resourceResult {
				close(started)
				select {
				case <-release:
					return original(ctx, sink)
				case <-ctx.Done():
					return resourceResult{Err: ctx.Err()}
				}
			}
			r.services.mu.Unlock()
			if err := r.Activate([]string{id}); err != nil {
				t.Fatal(err)
			}
			select {
			case <-started:
			case <-time.After(3 * time.Second):
				t.Fatal("worker did not start")
			}
			pending, err = r.Submit(m.Commands[0].Callback, "", nil, m.Config)
			if err != nil {
				t.Fatal(err)
			}
			pong := receiveResult(t, pending)
			if pong.Err != nil || len(pong.Effects) != 1 || pong.Effects[0].Argument != "pong" {
				t.Fatalf("worker blocked actor: %+v", pong)
			}
			close(release)
			pending, err = r.SubmitResource(receiveResource(t, r), nil, m.Config)
			if err != nil {
				t.Fatal(err)
			}
			completed := receiveResult(t, pending)
			if completed.Err != nil || len(completed.Effects) != 1 || completed.Effects[0].Argument != "complete" {
				t.Fatalf("managed match failed: %+v", completed)
			}
		})
	}
}

// TestAsyncEventMatcherActiveCancellation discards late worker results after immediate cancellation delivery.
func TestAsyncEventMatcherActiveCancellation(t *testing.T) {
	r := openTestRuntime(t, `wraith.events.match_async({ "*" }, "subject", function(ctx)
	assert(ctx.data.state == "cancelled")
	assert(ctx.data.result == nil or ctx.data.result.matches == nil)
end)`)
	m := r.Manifest()
	id := m.Resources[0]
	started, finished := make(chan struct{}), make(chan resourceResult, 1)
	r.services.mu.Lock()
	original := r.services.records[id].work
	r.services.records[id].work = func(ctx context.Context, sink *resourceSink) resourceResult {
		close(started)
		<-ctx.Done()
		result := original(ctx, sink)
		finished <- result
		return result
	}
	r.services.mu.Unlock()
	if err := r.Activate([]string{id}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("worker did not start")
	}
	if err := r.services.Cancel(id, "config"); err != nil {
		t.Fatal(err)
	}
	event := receiveResource(t, r)
	if event.Data["state"] != "cancelled" {
		t.Fatalf("cancelled worker published success: %+v", event)
	}
	select {
	case result := <-finished:
		if result.Err != context.Canceled || len(result.Data) != 0 {
			t.Fatalf("cancelled worker kept matches: %+v", result)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("cancelled worker did not exit")
	}
	pending, err := r.SubmitResource(event, nil, m.Config)
	if err != nil {
		t.Fatal(err)
	}
	if result := receiveResult(t, pending); result.Err != nil {
		t.Fatalf("cancellation callback failed: %+v", result)
	}
}

// TestAsyncEventMatcherOwnerRetirement invalidates completion only when the host accepts unloading.
func TestAsyncEventMatcherOwnerRetirement(t *testing.T) {
	r := openTestRuntime(t, `package.preload.matcher = function()
	return {
		setup = function()
			wraith.events.match_async({ "*" }, "subject", function()
				wraith.notify("owned")
			end)
		end,
	}
end
wraith.plugins.load("matcher")
wraith.commands.create("unload", function()
	wraith.plugins.unload("matcher")
end)`)
	m := r.Manifest()
	if err := r.Activate(m.Resources); err != nil {
		t.Fatal(err)
	}
	event := receiveResource(t, r)
	for _, accepted := range []bool{false, true} {
		pending, err := r.Submit(m.Commands[0].Callback, "", nil, m.Config)
		if err != nil {
			t.Fatal(err)
		}
		result := receiveResult(t, pending)
		if result.Err != nil || result.Manifest == nil || !r.ResourceValid(event) {
			t.Fatalf("unload changed authority before publication: %+v", result)
		}
		if err := r.Acknowledge(result.Revision, accepted); err != nil {
			t.Fatal(err)
		}
		if r.ResourceValid(event) == accepted {
			t.Fatalf("completion authority disagrees with accepted=%t", accepted)
		}
	}
	if _, err := r.SubmitResource(event, nil, m.Config); err == nil {
		t.Fatal("retired owner accepted a completion")
	}
}

// TestAsyncEventMatcherDiscardsRejectedReservations leaves no worker behind failed publication.
func TestAsyncEventMatcherDiscardsRejectedReservations(t *testing.T) {
	for _, failure := range []string{"error", "reject"} {
		t.Run(failure, func(t *testing.T) {
			suffix := ""
			if failure == "error" {
				suffix = `error("rollback")`
			}
			r := openTestRuntime(t, fmt.Sprintf(`wraith.commands.create("start", function()
	wraith.events.match_async({ "*" }, "subject", function()
		error("unaccepted matcher ran")
	end)
	wraith.commands.create("staged", function() end)
	%s
end)`, suffix))
			m := r.Manifest()
			pending, err := r.Submit(m.Commands[0].Callback, "", nil, m.Config)
			if err != nil {
				t.Fatal(err)
			}
			result := receiveResult(t, pending)
			if failure == "reject" {
				if result.Manifest == nil || result.Err != nil {
					t.Fatalf("missing publication: %+v", result)
				}
				if err := r.Acknowledge(result.Revision, false); err != nil {
					t.Fatal(err)
				}
			} else if result.Err == nil {
				t.Fatal("failed callback was accepted")
			}
			r.services.mu.Lock()
			remaining := len(r.services.records)
			r.services.mu.Unlock()
			if remaining != 0 {
				t.Fatalf("rejected publication retained %d workers", remaining)
			}
		})
	}
}

// TestAsyncEventMatcherCancellationPreventsResults keeps a reserved cancellation authoritative after activation.
func TestAsyncEventMatcherCancellationPreventsResults(t *testing.T) {
	r := openTestRuntime(t, `local id = wraith.events.match_async({ "*" }, "subject", function(ctx)
	assert(ctx.data.state == "cancelled" and ctx.data.done)
	assert(ctx.data.result == nil or ctx.data.result.matches == nil)
	wraith.notify("cancelled")
end)
wraith.resource.cancel(id)`)
	m := r.Manifest()
	if err := r.Activate(m.Resources); err != nil {
		t.Fatal(err)
	}
	event := receiveResource(t, r)
	pending, err := r.SubmitResource(event, nil, m.Config)
	if err != nil {
		t.Fatal(err)
	}
	result := receiveResult(t, pending)
	if result.Err != nil || len(result.Effects) != 1 || result.Effects[0].Argument != "cancelled" {
		t.Fatalf("cancelled matcher returned output: %+v", result)
	}
	r.DiscardResources([]string{event.ID})
	if r.ResourceValid(event) {
		t.Fatal("released completion retained authority")
	}
}

// TestAsyncEventMatcherCallbackFailureRetainsResult records consumer failure without retrying a terminal job.
func TestAsyncEventMatcherCallbackFailureRetainsResult(t *testing.T) {
	r := openTestRuntime(t, `wraith.events.match_async({ "*" }, "subject", function()
	error("consumer failed")
end)`)
	m := r.Manifest()
	if err := r.Activate(m.Resources); err != nil {
		t.Fatal(err)
	}
	event := receiveResource(t, r)
	pending, err := r.SubmitResource(event, nil, m.Config)
	if err != nil {
		t.Fatal(err)
	}
	if result := receiveResult(t, pending); result.Err == nil {
		t.Fatal("callback failure was hidden")
	}
	status, err := r.services.Status(event.ID, "config")
	if err != nil || status["state"] != "completed" || status["callback_error"] == nil || status["result"].(map[string]any)["matches"].([]any)[0] != true {
		t.Fatalf("terminal result was lost: %v, %v", status, err)
	}
	pending, err = r.SubmitResource(event, nil, m.Config)
	if err != nil {
		t.Fatal(err)
	}
	if replay := receiveResult(t, pending); replay.Err != nil || len(replay.Effects) != 0 {
		t.Fatalf("failed callback retried: %+v", replay)
	}
}
