package plugin

import (
	"fmt"
	"testing"
)

// TestEventMatcherRejectsInvalidArguments keeps malformed declarations visible even without a subject.
func TestEventMatcherRejectsInvalidArguments(t *testing.T) {
	r := openTestRuntime(t, `assert(wraith.capabilities.event_pattern_matching)
local matches = wraith.events.matches
assert(matches("*", "") and not matches("*", nil))
wraith.commands.create("verify", function(ctx)
	assert(ctx.match == "ambient")
	assert(not matches("ambient", nil) and matches("other", "other"))
	for _, value in ipairs({ false, 42, {}, function() end }) do
		assert(not pcall(matches, value, "subject"))
		assert(not pcall(matches, "*", value))
	end
	assert(not pcall(matches, nil, "subject"))
	for _, pattern in ipairs({ "[", "{", "a\\", "[z-a]", string.rep("x", 1025) }) do
		assert(not pcall(matches, pattern, nil))
		assert(not pcall(matches, pattern, "subject"))
	end
	for _, value in ipairs({ string.char(255), string.char(0), string.char(127) }) do
		assert(not pcall(matches, value, nil))
		assert(not pcall(matches, "*", value))
	end
	assert(matches(string.rep("é", 512), string.rep("é", 512)))
	assert(matches("*", string.rep("é", 2048)))
	assert(not pcall(matches, "*", string.rep("é", 2049)))
	assert(matches("?", "界") and not matches("?", "é"))
end)`)
	manifest := r.Manifest()
	pending, err := r.Submit(manifest.Commands[0].Callback, "", map[string]any{"match": "ambient"}, manifest.Config)
	if err != nil {
		t.Fatal(err)
	}
	result := receiveResult(t, pending)
	if result.Err != nil || result.Manifest != nil || len(result.Effects) != 0 {
		t.Fatalf("matcher changed state or accepted invalid arguments: %+v", result)
	}
}

// TestEventMatcherWorksInPureHooks makes matching usable in policies without opening event mutation.
func TestEventMatcherWorksInPureHooks(t *testing.T) {
	for _, operation := range []string{
		"",
		`emit("test.blocked", {})`,
		`dispatch_event("test.blocked", {}, { listeners = {} })`,
	} {
		t.Run(operation, func(t *testing.T) {
			body := ""
			if operation != "" {
				body = "assert(not pcall(function() " + operation + " end))"
			}
			r := openTestRuntime(t, fmt.Sprintf(`local matches = wraith.events.matches
local emit, dispatch_event = wraith.events.emit, wraith.events.dispatch
wraith.hooks.add("before_request", function(ctx)
	assert(matches("{local,remote}/*", ctx.request.model))
	assert(not pcall(matches, "[", nil))
	%s
	ctx.request.messages[1].content = "matched"
	return { request = ctx.request }
end)`, body))
			input := HookRequest{Kind: "before_request", Purpose: "chat", Request: &RequestData{
				Model: "local/model", Messages: []HookMessage{{Role: "user", Content: "original"}},
			}}
			result, err := r.Transform(t.Context(), input)
			if operation == "" {
				if err != nil || result.Request.Messages[0].Content != "matched" {
					t.Fatalf("pure matcher or caught syntax error poisoned the hook: %+v %v", result, err)
				}
			} else if err == nil {
				t.Fatal("matcher allowlist also permitted event mutation")
			}
		})
	}
}

// TestEventMatcherWorksInModuleMetadata preserves the same captured-function guard at resolution time.
func TestEventMatcherWorksInModuleMetadata(t *testing.T) {
	for _, operation := range []string{
		"",
		`emit("test.blocked", {})`,
		`dispatch_event("test.blocked", {}, { listeners = {} })`,
	} {
		t.Run(operation, func(t *testing.T) {
			e := moduleResolutionFixture(t)
			body := ""
			if operation != "" {
				body = "assert(not pcall(function() " + operation + " end))"
			}
			if err := e.L.DoString(fmt.Sprintf(`local matches = wraith.events.matches
local emit, dispatch_event = wraith.events.emit, wraith.events.dispatch
wraith.modules.provider(function(name)
	assert(matches("plugin.{one,two}", name))
	assert(not matches("*", nil))
	assert(not pcall(matches, "[", nil))
	%s
end)`, body)); err != nil {
				t.Fatal(err)
			}
			_, err := e.resolveModuleProvider(e.L, "plugin.one")
			if operation == "" && err != nil || operation != "" && err == nil {
				t.Fatalf("metadata matcher guard: %v", err)
			}
			if len(e.effects) != 0 {
				t.Fatal("metadata matching retained an effect")
			}
		})
	}
}
