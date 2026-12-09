package plugin

import (
	"strconv"
	"strings"
	"testing"
	"time"
)

const patternLimitsFixture = `local states, members, patterns, indices = {}, {}, {}, {}
for index = 1, 512 do
	patterns[index], indices[index] = string.format("%03d", index) .. string.rep("x", 125), index
end
patterns[512] = string.rep("d", 128)
for index = 1, 63 do
	local name = "candidate" .. index
	states[name] = { managed = true, loaded = false }
	members[index] = { name = name, unconditional = false, pattern_indices = indices }
	package.preload[name] = function()
		return {
			setup = function() end,
			identity = function()
				error("identity exports must not run")
			end,
		}
	end
	wraith.plugins.load(name, {}, { dependency = false })
end

local encoded, encode = 0, wraith.json.encode
wraith.json.encode = function(value, limits)
	local result = encode(value, limits)
	if type(value) == "table" and value.event == "test.pattern" and value.candidates then
		encoded = #result
	end
	return result
end
require("wraith.manager.event_coordinator").new(
	{
		{ event = "test.pattern", patterns = patterns, members = members },
	},
	{
		states = function()
			return states
		end,
		identity = function(name)
			return wraith.plugins.identity(name)
		end,
	},
	nil,
	function(envelope, cohort)
		assert(envelope.match == string.rep("d", 128))
		assert(#envelope.data == 3000 and #cohort == 63)
		wraith.notify("delivered")
	end
)
wraith.commands.create("measure", function()
	wraith.notify(tostring(encoded))
end)
wraith.commands.create("inspect", function(ctx)
	assert(#require("wraith.manager.install_continuations").pending() == tonumber(ctx.argument))
end, "inspect", { arguments = true })
wraith.commands.create("retain", function()
	local receipts = require("wraith.manager.install_continuations")
	local resource = wraith.timer.start(1, function() end)
	local receipt = receipts.add("capture.budget", function() end, { resource = resource })
	receipts.cancel(receipt)
end)`

// TestManagerPatternEventBoundsCaptureAndSelection exercises maximum cohorts through actual callback deadlines.
func TestManagerPatternEventBoundsCaptureAndSelection(t *testing.T) {
	r := openManagerRuntime(t, patternLimitsFixture)
	subject := "absent"
	snapshot := map[string]any{"target": "original", "session": map[string]any{"id": "session"}}
	started := time.Now()
	first := submitPatternEvent(t, r, &subject, "")
	if first.Err != nil || len(r.Diagnostics()) != 0 || len(first.Effects) != 1 || first.Effects[0].Name != "resource.activate" {
		t.Fatalf("maximum cohort capture: %+v, diagnostics: %v", first, r.Diagnostics())
	}
	t.Logf("63 candidates and 512 patterns submitted in %s", time.Since(started))
	acceptPatternResult(t, r, first)
	acceptPatternResult(t, r, completePatternEvent(t, r, snapshot))
	managerCommand(t, r, "inspect", "0")

	measurement := submitManagerCommand(t, r, "measure", "")
	if measurement.Err != nil || len(measurement.Effects) != 1 || measurement.Effects[0].Name != "notify" {
		t.Fatalf("capture measurement: %+v", measurement)
	}
	overhead, err := strconv.Atoi(measurement.Effects[0].Argument)
	if err != nil || overhead <= 0 || overhead >= 128<<10 {
		t.Fatalf("invalid capture overhead %d: %v", overhead, err)
	}

	payload := strings.Repeat("x", (128<<10)-overhead)
	started = time.Now()
	boundary := submitPatternEvent(t, r, &subject, payload)
	if boundary.Err != nil || len(r.Diagnostics()) != 0 || len(boundary.Effects) != 1 || boundary.Effects[0].Name != "resource.activate" {
		t.Fatalf("128 kib envelope rejected: %+v, diagnostics: %v", boundary, r.Diagnostics())
	}
	t.Logf("128 kib envelope submitted in %s", time.Since(started))
	acceptPatternResult(t, r, boundary)
	started = time.Now()
	consumed := completePatternEvent(t, r, snapshot)
	if consumed.Err != nil || len(consumed.Effects) != 1 || consumed.Effects[0].Name != "resource.release" {
		t.Fatalf("maximum nonmatching selection: %+v", consumed)
	}
	t.Logf("63 by 512 nonmatching selection and receipt delivery completed in %s", time.Since(started))
	acceptPatternResult(t, r, consumed)
	managerCommand(t, r, "inspect", "0")

	overflow := submitPatternEvent(t, r, &subject, payload+"x")
	if overflow.Err != nil || !strings.Contains(strings.Join(r.Diagnostics(), "\n"), "json.encode: result exceeds byte limit") || overflow.Manifest != nil || len(overflow.Effects) != 0 {
		t.Fatalf("oversized envelope reserved work: %+v", overflow)
	}
	managerCommand(t, r, "inspect", "0")
	r.services.mu.Lock()
	retained := len(r.services.records)
	r.services.mu.Unlock()
	if retained != 0 {
		t.Fatalf("capture leaked matcher handles: %d", retained)
	}
}

// TestManagerPatternEventBoundsCaptureNodes admits dense valid payloads and rejects excess nodes before reservation.
func TestManagerPatternEventBoundsCaptureNodes(t *testing.T) {
	for _, count := range []int{3000, 4096} {
		t.Run(strconv.Itoa(count), func(t *testing.T) {
			r := openManagerRuntime(t, patternLimitsFixture)
			subject := strings.Repeat("d", 128)
			payload := make([]any, count)
			for index := range payload {
				payload[index] = index
			}
			result := submitPatternEvent(t, r, &subject, payload)
			if count == 3000 {
				if result.Err != nil || len(r.Diagnostics()) != 0 || len(result.Effects) != 1 || result.Effects[0].Name != "resource.activate" {
					t.Fatalf("valid dense capture rejected: %+v, diagnostics: %v", result, r.Diagnostics())
				}
				acceptPatternResult(t, r, result)
				current := map[string]any{"target": "original", "session": map[string]any{"id": "session"}}
				delivered := completePatternEvent(t, r, current)
				if delivered.Err != nil || len(delivered.Effects) != 2 || delivered.Effects[0].Name != "resource.release" || delivered.Effects[1].Name != "notify" || delivered.Effects[1].Argument != "delivered" {
					t.Fatalf("dense payload delivery failed: %+v", delivered)
				}
				acceptPatternResult(t, r, delivered)
			} else if result.Err != nil || !strings.Contains(strings.Join(r.Diagnostics(), "\n"), "json.encode: value exceeds depth, item or byte limit") || result.Manifest != nil || len(result.Effects) != 0 {
				t.Fatalf("oversized capture nodes accepted: %+v, diagnostics: %v", result, r.Diagnostics())
			}
			managerCommand(t, r, "inspect", "0")
			r.services.mu.Lock()
			retained := len(r.services.records)
			r.services.mu.Unlock()
			if retained != 0 {
				t.Fatalf("capture leaked matcher handles: %d", retained)
			}
		})
	}
}

// TestManagerPatternEventCaptureWithRetainedResources accounts for receipt cleanup metadata at host capacity.
// release is left unapplied to reproduce cleanup abandoned after accepted publication.
func TestManagerPatternEventCaptureWithRetainedResources(t *testing.T) {
	r := openManagerRuntime(t, patternLimitsFixture)
	for range 127 {
		result := submitManagerCommand(t, r, "retain", "")
		if result.Err != nil || result.Manifest == nil || len(result.Effects) != 2 || result.Effects[0].Name != "resource.activate" || result.Effects[1].Name != "resource.release" {
			t.Fatalf("retained receipt setup: %+v", result)
		}
		if err := r.Acknowledge(result.Revision, true); err != nil {
			t.Fatal(err)
		}
		if err := r.Activate([]string{result.Effects[0].Argument}); err != nil {
			t.Fatal(err)
		}
		completed := receiveResource(t, r)
		if completed.ID != result.Effects[0].Argument || completed.Data["state"] != "completed" {
			t.Fatalf("retained work did not finish: %+v", completed)
		}
	}
	managerCommand(t, r, "inspect", "0")
	subject := "absent"
	started := time.Now()
	observed := submitPatternEvent(t, r, &subject, strings.Repeat("x", 120000))
	if observed.Err != nil || len(r.Diagnostics()) != 0 || len(observed.Effects) != 1 || observed.Effects[0].Name != "resource.activate" {
		t.Fatalf("retained metadata exhausted observer budget: %+v, diagnostics: %v", observed, r.Diagnostics())
	}
	t.Logf("large capture with 127 retained receipts submitted in %s", time.Since(started))
	acceptPatternResult(t, r, observed)
	current := map[string]any{"target": "original", "session": map[string]any{"id": "session"}}
	acceptPatternResult(t, r, completePatternEvent(t, r, current))
	managerCommand(t, r, "inspect", "0")
	r.services.mu.Lock()
	retained := len(r.services.records)
	r.services.mu.Unlock()
	if retained != 127 {
		t.Fatalf("capture retained %d resources, want 127 original handles", retained)
	}
}
