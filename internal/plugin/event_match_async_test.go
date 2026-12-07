package plugin

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

// TestAsyncEventMatcherRejectsArguments reserves no work for invalid shapes or byte limits.
func TestAsyncEventMatcherRejectsArguments(t *testing.T) {
	r := openTestRuntime(t, `assert(wraith.capabilities.event_pattern_matching_async)
wraith.commands.create("validate", function()
	local match = wraith.events.match_async
	local callback = function()
		error("invalid reservation ran")
	end
	for _, patterns in ipairs({
		false,
		42,
		"*",
		{ false },
		{ 42 },
		{ {} },
		{ [2] = "*" },
		{ [0] = "*" },
		{ [-1] = "*" },
		{ [1.5] = "*" },
		{ ["1"] = "*" },
		{ "*", named = "*" },
		{ string.rep("a", 1025) },
		{ string.char(255) },
	}) do
		assert(not pcall(match, patterns, "subject", callback))
	end
	for byte = 0, 31 do
		assert(not pcall(match, { string.char(byte) }, nil, callback))
	end
	assert(not pcall(match, { string.char(127) }, nil, callback))
	assert(not pcall(match, nil, nil, callback))
	assert(not pcall(match, { "*" }, nil, false))
	assert(not pcall(match, { "*" }, nil))
	assert(not pcall(match, { "*" }, nil, callback, "extra"))
	for _, subject in ipairs({ false, 42, {}, string.rep("é", 2049), string.char(255), "a\nb" }) do
		assert(not pcall(match, { "*" }, subject, callback))
	end
	local patterns = {}
	for index = 1, 513 do
		patterns[index] = "*"
	end
	assert(not pcall(match, patterns, nil, callback))
	patterns[513] = nil
	for index = 1, 512 do
		patterns[index] = string.rep("a", 128)
	end
	patterns[512] = patterns[512] .. "a"
	assert(not pcall(match, patterns, nil, callback))
end)`)
	m := r.Manifest()
	pending, err := r.Submit(m.Commands[0].Callback, "", nil, m.Config)
	if err != nil {
		t.Fatal(err)
	}
	result := receiveResult(t, pending)
	if result.Err != nil || len(result.Effects) != 0 || result.Manifest != nil {
		t.Fatalf("invalid argument retained work: %+v", result)
	}
	r.services.mu.Lock()
	defer r.services.mu.Unlock()
	if len(r.services.records) != 0 {
		t.Fatal("invalid argument reserved a resource")
	}
}

// TestAsyncEventMatcherReturnsDetachedOrderedResults preserves duplicate positions and retained status.
func TestAsyncEventMatcherReturnsDetachedOrderedResults(t *testing.T) {
	r := openTestRuntime(t, `local patterns = { "scope/*", "other", "scope/*", "?", "" }
local id = wraith.events.match_async(patterns, "scope/web", function(ctx)
	assert(ctx.resource.kind == "events.match" and ctx.resource.final)
	assert(ctx.data.state == "completed" and ctx.data.done)
	local matches = ctx.data.result.matches
	assert(#matches == 5 and matches[1] and not matches[2] and matches[3] and not matches[4] and not matches[5])
	matches[1] = false
	wraith.notify("matched")
end)
patterns[1], patterns[2] = "changed", "scope/*"
assert(wraith.resource.status(id).state == "reserved")`)
	m := r.Manifest()
	if len(m.Resources) != 1 {
		t.Fatalf("expected one reservation: %v", m.Resources)
	}
	select {
	case event := <-r.Events():
		t.Fatalf("unaccepted matcher ran: %+v", event)
	default:
	}
	if err := r.Activate(m.Resources); err != nil {
		t.Fatal(err)
	}
	event := receiveResource(t, r)
	pending, err := r.SubmitResource(event, nil, m.Config)
	if err != nil {
		t.Fatal(err)
	}
	result := receiveResult(t, pending)
	if result.Err != nil || len(result.Effects) != 1 || result.Effects[0].Argument != "matched" {
		t.Fatalf("matcher callback: %+v", result)
	}
	status, err := r.services.Status(event.ID, "config")
	if err != nil || status["result"].(map[string]any)["matches"].([]any)[0] != true {
		t.Fatalf("callback mutated retained result: %v, %v", status, err)
	}
	pending, err = r.SubmitResource(event, nil, m.Config)
	if err != nil {
		t.Fatal(err)
	}
	if replay := receiveResult(t, pending); replay.Err != nil || len(replay.Effects) != 0 {
		t.Fatalf("completion replayed: %+v", replay)
	}
}

// TestAsyncEventMatcherWorker validates all syntax before exposing a complete ordered result.
func TestAsyncEventMatcherWorker(t *testing.T) {
	for _, test := range []struct {
		name     string
		patterns []string
		subject  *string
		want     []any
		failure  string
	}{
		{name: "empty", want: []any{}},
		{name: "nil", patterns: []string{"", "*", "?"}, want: []any{false, false, false}},
		{name: "empty subject", patterns: []string{"", "*", "?"}, subject: new(""), want: []any{true, true, false}},
		{name: "unicode", patterns: []string{"?", "界", "[a-z]", "界"}, subject: new("界"), want: []any{true, true, false, true}},
		{name: "grammar", patterns: []string{"{src,lib}/*", "src/\\*", "src/[a-z]*"}, subject: new("src/*"), want: []any{true, true, false}},
		{name: "syntax with nil", patterns: []string{"*", "["}, failure: "event pattern 2:"},
		{name: "syntax with subject", patterns: []string{"*", "["}, subject: new("subject"), failure: "event pattern 2:"},
	} {
		t.Run(test.name, func(t *testing.T) {
			result := matchEventPatterns(t.Context(), test.patterns, test.subject)
			if test.failure != "" {
				if result.Err == nil || !strings.Contains(result.Err.Error(), test.failure) || len(result.Data) != 0 {
					t.Fatalf("syntax error exposed partial results: %+v", result)
				}
				return
			}
			if result.Err != nil || !reflect.DeepEqual(result.Data["matches"], test.want) {
				t.Fatalf("worker result: %+v, want %v", result, test.want)
			}
		})
	}
	for _, deadline := range []bool{false, true} {
		ctx, cancel := context.WithCancel(t.Context())
		want := context.Canceled
		if deadline {
			cancel()
			ctx, cancel = context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
			want = context.DeadlineExceeded
		} else {
			cancel()
		}
		result := matchEventPatterns(ctx, []string{"*"}, new("subject"))
		cancel()
		if !errors.Is(result.Err, want) || len(result.Data) != 0 {
			t.Fatalf("cancelled worker returned results: %+v", result)
		}
	}
}

// TestAsyncEventMatcherReportsSyntaxFailure defers grammar errors to the accepted resource callback.
func TestAsyncEventMatcherReportsSyntaxFailure(t *testing.T) {
	r := openTestRuntime(t, `wraith.events.match_async({ "*", "[" }, nil, function(ctx)
	assert(ctx.data.state == "failed" and ctx.data.done)
	assert(ctx.data.error:find("event pattern 2:", 1, true))
	assert(ctx.data.result == nil or ctx.data.result.matches == nil)
	wraith.notify("failed")
end)`)
	m := r.Manifest()
	if err := r.Activate(m.Resources); err != nil {
		t.Fatal(err)
	}
	pending, err := r.SubmitResource(receiveResource(t, r), nil, m.Config)
	if err != nil {
		t.Fatal(err)
	}
	result := receiveResult(t, pending)
	if result.Err != nil || len(result.Effects) != 1 || result.Effects[0].Argument != "failed" {
		t.Fatalf("syntax failure delivery: %+v", result)
	}
}

// TestAsyncEventMatcherRemainsForbiddenInPureContexts keeps reservations out of metadata and transforms.
func TestAsyncEventMatcherRemainsForbiddenInPureContexts(t *testing.T) {
	operation := `assert(not pcall(match, { "*" }, nil, function() end))`
	r := openTestRuntime(t, fmt.Sprintf(`local match = wraith.events.match_async
wraith.hooks.add("before_request", function(ctx)
	%s
	return ctx
end)`, operation))
	_, err := r.Transform(t.Context(), HookRequest{Kind: "before_request", Purpose: "chat", Request: &RequestData{}})
	if err == nil {
		t.Fatal("caught async reservation bypassed pure hook guard")
	}
	e := moduleResolutionFixture(t)
	if err := e.L.DoString(fmt.Sprintf(`local match = wraith.events.match_async
wraith.modules.provider(function()
	%s
end)`, operation)); err != nil {
		t.Fatal(err)
	}
	if _, err := e.resolveModuleProvider(e.L, "plugin.example"); err == nil || len(e.effects) != 0 {
		t.Fatalf("metadata reserved async work: %v, effects=%v", err, e.effects)
	}
}
