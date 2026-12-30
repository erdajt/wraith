package plugin

import (
	"strconv"
	"strings"
	"testing"
)

// TestManagerPatternCaptureUsesRealLoaderAtCapacity admits maximum cohorts with actual package state and generation
// lookups.
func TestManagerPatternCaptureUsesRealLoaderAtCapacity(t *testing.T) {
	r := openManagerRuntime(t, `local declarations, rows, members, patterns, indices = {}, {}, {}, {}, {}
for index = 1, 512 do
	patterns[index], indices[index] = string.format("%03d", index) .. string.rep("x", 125), index
end
patterns[512] = string.rep("d", 128)
for index = 1, 63 do
	local name = "candidate" .. index
	declarations[index] = { name = name, dir = "/tmp/" .. name, main = name, opts = {}, lazy = true }
	rows[index] = { name = name, path = "/tmp/" .. name }
	members[index] = { name = name, unconditional = false, pattern_indices = indices }
	package.preload[name] = function()
		return { setup = function() end }
	end
end
local graph = require("wraith.manager.spec").normalize(declarations)
local encoded, encode = 0, wraith.json.encode
wraith.json.encode = function(value, limits)
	local result = encode(value, limits)
	if type(value) == "table" and value.event == "test.pattern" and value.candidates then
		encoded = #result
	end
	return result
end
package.preload.capture_manager = function()
	return {
		setup = function() end,
		configure = function()
			local installations = require("wraith.manager.loader_installations").new(graph, rows)
			local constructor = require("wraith.manager.loader").new
			wraith.capabilities.plugins_identity = false
			local ok, failure = pcall(constructor, graph, installations, "capture_manager")
			assert(not ok and tostring(failure):find("plugin state, identity", 1, true))
			assert(package.preload["wraith.manager.package.candidate1.init"] == nil)
			wraith.capabilities.plugins_identity = true
			local loader = constructor(graph, installations, "capture_manager")
			loader.initialize()
			require("wraith.manager.event_coordinator").new(
				{ { event = "test.pattern", patterns = patterns, members = members } },
				loader,
				nil,
				function(envelope, cohort)
					assert(#cohort == 63 and envelope.match == patterns[512])
					for _, member in ipairs(cohort) do
						assert(member.identity ~= nil and member.identity == loader.identity(member.name))
					end
					wraith.notify(tostring(#envelope.data))
				end
			)
		end,
	}
end
wraith.plugins.load("capture_manager")
wraith.plugins.call("capture_manager", "configure")
wraith.commands.create("measure", function()
	wraith.notify(tostring(encoded))
end)`)
	subject := strings.Repeat("d", 128)
	current := map[string]any{"target": "original", "session": map[string]any{"id": "session"}}
	boundary := 0
	for _, kind := range []string{"baseline", "bytes", "nodes"} {
		var payload any = ""
		want := 0
		switch kind {
		case "bytes":
			want = boundary
			payload = strings.Repeat("x", want)
		case "nodes":
			want = 3000
			values := make([]any, want)
			for index := range values {
				values[index] = index
			}
			payload = values
		}
		observed := submitPatternEvent(t, r, &subject, payload)
		if observed.Err != nil || len(r.Diagnostics()) != 0 || len(observed.Effects) != 1 || observed.Effects[0].Name != "resource.activate" {
			t.Fatalf("real loader %s capture failed: %+v, diagnostics: %v", kind, observed, r.Diagnostics())
		}
		acceptPatternResult(t, r, observed)
		delivered := completePatternEvent(t, r, current)
		if delivered.Err != nil || len(delivered.Effects) != 2 || delivered.Effects[0].Name != "resource.release" || delivered.Effects[1].Name != "notify" || delivered.Effects[1].Argument != strconv.Itoa(want) {
			t.Fatalf("real loader %s delivery failed: %+v", kind, delivered)
		}
		acceptPatternResult(t, r, delivered)
		if kind == "baseline" {
			measurement := submitManagerCommand(t, r, "measure", "")
			if measurement.Err != nil || len(measurement.Effects) != 1 || measurement.Effects[0].Name != "notify" {
				t.Fatalf("capture measurement failed: %+v", measurement)
			}
			overhead, err := strconv.Atoi(measurement.Effects[0].Argument)
			if err != nil || overhead <= 0 || overhead >= 128<<10 {
				t.Fatalf("invalid capture overhead %d: %v", overhead, err)
			}
			boundary = (128 << 10) - overhead
		}
	}
	r.services.mu.Lock()
	retained := len(r.services.records)
	r.services.mu.Unlock()
	if retained != 0 {
		t.Fatalf("real loader capture retained %d resources", retained)
	}
}
