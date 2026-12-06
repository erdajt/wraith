package plugin

import (
	"encoding/json"
	"fmt"
	"testing"
)

// recordingCompleter reports what the typed entry received, then tries to corrupt it for a later request.
const recordingCompleter = `function(ctx)
	completer_runs = (completer_runs or 0) + 1
	local query, invocation = ctx.data, ctx.invocation
	seen_query = table.concat({
		query.name, query.typed_name, query.origin, query.line, query.argument,
		tostring(query.bang), tostring(query.cursor), tostring(query.argument_start),
	}, "|")
	seen_binding = table.concat({ invocation.kind, invocation.name, invocation.method }, "|")
	seen_id, seen_marker = invocation.id, ctx.marker
	query.argument, invocation.kind, ctx.marker = "mutated", "provider", "mutated"
	wraith.invocation.fail(seen_id, "probe")
end`

// TestCompletionEntrySeesImmutableQuery checks the context a claimed request gives its completer.
// neither the host's notice copy, the workspace snapshot nor an earlier callback can change the admitted query.
func TestCompletionEntrySeesImmutableQuery(t *testing.T) {
	e, r, request := completionActorFixture(t, recordingCompleter, "")
	query := request.Completion.Query
	want := fmt.Sprintf("%s|%s|%s|%s|%s|%t|%d|%d", query.Name, query.TypedName, query.Origin, query.Line, query.Argument, query.Bang, query.Cursor, query.ArgumentStart)
	data, err := json.Marshal(query)
	if err != nil {
		t.Fatal(err)
	}

	for run, marker := range []string{"first", "second"} {
		call, err := r.BeginInvocation(t.Context(), request)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(call.Close)
		start := receiveInvocationNotice(t, r.invocations)
		if start.ID != call.ID || start.Completion == nil || string(start.Data) != string(data) {
			t.Fatalf("native notice did not describe the admitted query: %+v", start)
		}

		start.Data = json.RawMessage(`{"argument":"forged"}`)
		start.Binding.Name, start.Completion.Query.Argument = "forged", "forged"
		snapshot := map[string]any{"marker": marker, "data": "forged", "invocation": map[string]any{"id": "forged", "kind": "forged"}}
		result := invokeQueued(t, e, r, claimCompletionNotice(t, e, r, start, snapshot))
		if result.Err != nil || result.Manifest != nil || result.Invocation != call.ID || luaCount(e, "completer_runs") != run+1 {
			t.Fatalf("typed entry did not run once for its request: %+v", result)
		}

		if luaText(e, "seen_query") != want || luaText(e, "seen_binding") != "completion|probe|complete" {
			t.Fatalf("completer saw a different request: %q %q", luaText(e, "seen_query"), luaText(e, "seen_binding"))
		}
		if luaText(e, "seen_id") != call.ID || luaText(e, "seen_marker") != marker {
			t.Fatalf("completer saw a stale id or workspace: %q %q", luaText(e, "seen_id"), luaText(e, "seen_marker"))
		}
		r.invocations.mu.Lock()
		record := r.invocations.records[call.ID]
		intact := record.completion.Query == query && string(record.data) == string(data) && record.binding.Kind == "completion"
		r.invocations.mu.Unlock()
		if !intact || request.Completion.Query != query {
			t.Fatal("lua or the notice copy changed the admitted query")
		}

		commitCompletionReplies(t, r, result)
		if event := receiveCompletionTerminal(t, call); event.Error != "probe" {
			t.Fatalf("completer did not settle its request: %+v", event)
		}
	}
}

// TestCompletionEntryRefusesSecondClaim gives one request exactly one typed entry at every later stage.
func TestCompletionEntryRefusesSecondClaim(t *testing.T) {
	e, r, request := completionActorFixture(t, countingCompleter, "")
	call, err := r.BeginInvocation(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	defer call.Close()
	start := receiveInvocationNotice(t, r.invocations)
	refuse := func(stage string, waiting int) {
		t.Helper()
		if _, err := r.SubmitInvocation(cloneInvocationStart(start), nil, e.manifest.Config); err == nil {
			t.Fatalf("%s request was claimed twice", stage)
		}
		if len(r.queue) != 0 || len(r.waiting) != waiting {
			t.Fatalf("%s refusal changed the queue: %d queued, %d waiting", stage, len(r.queue), len(r.waiting))
		}
	}

	queued := claimCompletionNotice(t, e, r, start, nil)
	if queued.request.callback != request.Binding.Callback || queued.request.invocation == nil || queued.request.invocationID != call.ID {
		t.Fatalf("claim queued the wrong typed request: %+v", queued.request)
	}
	refuse("queued", 1)

	result := invokeQueued(t, e, r, queued)
	if result.Err != nil || result.Invocation != call.ID || luaCount(e, "completer_runs") != 1 {
		t.Fatalf("claimed request did not enter its completer once: %+v", result)
	}
	refuse("replied", 0)

	commitCompletionReplies(t, r, result)
	if event := receiveCompletionTerminal(t, call); event.Error != "probe" {
		t.Fatalf("completer did not settle its request: %+v", event)
	}
	refuse("settled", 0)
	if luaCount(e, "completer_runs") != 1 {
		t.Fatal("refused claim entered the completer")
	}
}
