package plugin

import (
	"fmt"
	"strings"
	"testing"
)

// TestEventMatchMetadataPreservesPayloads separates explicit subjects from data and the incoming context.
func TestEventMatchMetadataPreservesPayloads(t *testing.T) {
	for _, test := range []struct {
		name    string
		options string
		match   *string
	}{
		{name: "nil", options: "nil"},
		{name: "empty options", options: "{}"},
		{name: "nil subject", options: "{ match = nil }"},
		{name: "empty subject", options: `{ match = "" }`, match: new(string)},
		{name: "unicode", options: `{ match = "work/工具" }`, match: new("work/工具")},
		{name: "byte boundary", options: `{ match = string.rep("é", 2048) }`, match: new(strings.Repeat("é", 2048))},
	} {
		t.Run(test.name, func(t *testing.T) {
			r := openTestRuntime(t, fmt.Sprintf(`assert(wraith.capabilities.event_match_metadata)
local id = wraith.events.on("test.destination", function() end)
local native = wraith.events.on("ready", function() end)
wraith.commands.create("emit", function(ctx)
	assert(ctx.match == "incoming")
	local data = { match = "payload", value = "original" }
	local options = %s
	wraith.events.emit("test.destination", data, options)
	local targeted = { listeners = { id }, match = options and options.match }
	wraith.events.dispatch("test.destination", data, targeted)
	if options then
		options.match = "changed"
	end
	targeted.match, data.value = "changed", "changed"
	wraith.events.emit("test.destination", "scalar")
	wraith.events.emit("test.destination", nil)
	wraith.events.dispatch("ready", nil, { listeners = { native }, match = "native" })
end)`, test.options))
			manifest := r.Manifest()
			pending, err := r.Submit(manifest.Commands[0].Callback, "", map[string]any{"match": "incoming"}, manifest.Config)
			if err != nil {
				t.Fatal(err)
			}
			result := receiveResult(t, pending)
			if result.Err != nil || len(result.Effects) != 5 {
				t.Fatalf("event emission: %+v", result)
			}
			for index, effect := range result.Effects[:2] {
				if test.match == nil && effect.Match != nil || test.match != nil && (effect.Match == nil || *effect.Match != *test.match) {
					t.Fatalf("effect %d subject: got %v, want %v", index, effect.Match, test.match)
				}
				data := effect.Data
				if index == 1 {
					data = effect.Data.(EventDelivery).Data
				}
				payload, ok := data.(map[string]any)
				if !ok || payload["match"] != "payload" || payload["value"] != "original" {
					t.Fatalf("effect %d changed payload: %#v", index, data)
				}
			}
			if result.Effects[2].Match != nil || result.Effects[2].Data != "scalar" || result.Effects[3].Match != nil || result.Effects[3].Data != nil {
				t.Fatal("legacy event payloads inherited the current or previous subject")
			}
			if native := result.Effects[4]; native.Argument != "ready" || native.Match == nil || *native.Match != "native" {
				t.Fatalf("native targeted delivery lost subject: %+v", native)
			}
		})
	}
}

// TestEventMatchValidationRejectsWithoutEffects checks strict types and byte limits before publication.
func TestEventMatchValidationRejectsWithoutEffects(t *testing.T) {
	r := openTestRuntime(t, `local id = wraith.events.on("test.destination", function() end)
wraith.commands.create("validate", function()
	local invalid = {
		false,
		42,
		"subject",
		function() end,
		{ unknown = true },
		{ [1] = "subject" },
		{ match = 42 },
		{ match = false },
		{ match = {} },
		{ match = function() end },
		{ match = string.rep("a", 4097) },
		{ match = string.rep("é", 2049) },
		{ match = string.char(255) },
		{ match = string.char(192, 128) },
		{ match = string.char(237, 160, 128) },
	}
	for byte = 0, 31 do
		invalid[#invalid + 1] = { match = "left" .. string.char(byte) .. "right" }
	end
	invalid[#invalid + 1] = { match = string.char(127) }
	for index, options in ipairs(invalid) do
		assert(not pcall(wraith.events.emit, "test.destination", {}, options), "emit accepted " .. index)
		if type(options) == "table" then
			options.listeners = { id }
		end
		assert(not pcall(wraith.events.dispatch, "test.destination", {}, options), "dispatch accepted " .. index)
	end
	assert(not pcall(wraith.events.emit, "ready", {}, { match = "subject" }))
	wraith.events.emit("test.destination", "valid", { match = "accepted" })
end)`)
	manifest := r.Manifest()
	pending, err := r.Submit(manifest.Commands[0].Callback, "", nil, manifest.Config)
	if err != nil {
		t.Fatal(err)
	}
	result := receiveResult(t, pending)
	if result.Err != nil || result.Manifest != nil || len(result.Effects) != 1 {
		t.Fatalf("invalid options changed host state: %+v", result)
	}
	if effect := result.Effects[0]; effect.Data != "valid" || effect.Match == nil || *effect.Match != "accepted" {
		t.Fatalf("valid event after rejected options: %+v", effect)
	}
}

// TestEventMatchFailureDiscardsQueuedSubjects keeps rejected callbacks from leaking event metadata.
func TestEventMatchFailureDiscardsQueuedSubjects(t *testing.T) {
	r := openTestRuntime(t, `wraith.commands.create("fail", function()
	wraith.events.emit("test.destination", "discarded", { match = "discarded" })
	error("callback failed")
end)
wraith.commands.create("retry", function()
	wraith.events.emit("test.destination", "fresh")
end)`)
	manifest := r.Manifest()
	callbacks := map[string]string{}
	for _, command := range manifest.Commands {
		callbacks[command.Name] = command.Callback
	}
	for _, name := range []string{"fail", "retry"} {
		pending, err := r.Submit(callbacks[name], "", nil, manifest.Config)
		if err != nil {
			t.Fatal(err)
		}
		result := receiveResult(t, pending)
		if name == "fail" {
			if result.Err == nil || len(result.Effects) != 0 {
				t.Fatalf("failed callback retained its event: %+v", result)
			}
			continue
		}
		if result.Err != nil || len(result.Effects) != 1 || result.Effects[0].Match != nil || result.Effects[0].Data != "fresh" {
			t.Fatalf("retry inherited discarded subject: %+v", result)
		}
	}
}

// TestEventMatchOptionsPreserveHookGuards rejects captured event functions in read-only callbacks.
func TestEventMatchOptionsPreserveHookGuards(t *testing.T) {
	for _, operation := range []string{
		`emit("test.destination", {}, { match = "subject" })`,
		`dispatch_event("test.destination", {}, { listeners = { id }, match = "subject" })`,
	} {
		for _, mode := range []string{"pure", "metadata"} {
			t.Run(mode+operation, func(t *testing.T) {
				e := moduleResolutionFixture(t)
				if err := e.L.DoString(fmt.Sprintf(`local emit, dispatch_event = wraith.events.emit, wraith.events.dispatch
local id = wraith.events.on("test.destination", function() end)
probe_match = function()
	assert(not pcall(function()
		%s
	end))
end`, operation)); err != nil {
					t.Fatal(err)
				}
				e.pureHook = mode == "pure"
				if mode == "metadata" {
					e.moduleResolving = []string{"probe"}
				}
				err := e.L.DoString(`probe_match()`)
				e.pureHook, e.moduleResolving = false, nil
				if err != nil || mode == "pure" && e.hookViolation == nil || mode == "metadata" && e.moduleViolation == nil {
					t.Fatal("event options bypassed captured function guard", err)
				}
				if len(e.effects) != 0 {
					t.Fatal("prohibited event retained an effect")
				}
			})
		}
	}
}

// TestEventMatchCoalescingRetainsOneCompleteSnapshot keeps the latest subject paired with its payload.
func TestEventMatchCoalescingRetainsOneCompleteSnapshot(t *testing.T) {
	r := openTestRuntime(t, `wraith.events.on("window_changed", function(ctx)
	assert(ctx.match == ctx.data.value)
	wraith.notify(ctx.match)
end)
wraith.commands.create("hold", function()
	wraith.commands.create("child", function() end)
end)`)
	manifest := r.Manifest()
	pending, err := r.Submit(manifest.Commands[0].Callback, "", nil, manifest.Config)
	if err != nil {
		t.Fatal(err)
	}
	held := receiveResult(t, pending)
	if held.Err != nil || held.Manifest == nil {
		t.Fatalf("missing publication barrier: %+v", held)
	}

	var replies []<-chan Result
	for _, value := range []string{"first", "second"} {
		snapshot := map[string]any{"match": value, "data": map[string]any{"value": value}}
		reply, err := r.Submit("", "window_changed", snapshot, manifest.Config)
		if err != nil {
			t.Fatal(err)
		}
		replies = append(replies, reply)
		snapshot["match"] = "changed"
	}
	if err := r.Acknowledge(held.Revision, true); err != nil {
		t.Fatal(err)
	}
	first, second := receiveResult(t, replies[0]), receiveResult(t, replies[1])
	if first.Err != nil || len(first.Effects) != 0 {
		t.Fatalf("superseded matched event was delivered: %+v", first)
	}
	if second.Err != nil || len(second.Effects) != 1 || second.Effects[0].Argument != "second" {
		t.Fatalf("latest matched event lost its envelope: %+v", second)
	}
}
