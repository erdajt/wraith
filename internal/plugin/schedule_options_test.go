package plugin

import (
	"fmt"
	"reflect"
	"testing"
)

// TestScheduleOptionsRejectBeforeAllocation keeps invalid options from consuming pending work.
func TestScheduleOptionsRejectBeforeAllocation(t *testing.T) {
	for _, options := range []string{
		`true`, `1`, `"detached"`, `{ detached = "true" }`, `{ detached = 1 }`,
		`{ unknown = true }`, `{ [1] = true }`, `setmetatable({}, {})`,
	} {
		t.Run(options, func(t *testing.T) {
			e := moduleProviderFixture(t)
			e.L.SetContext(t.Context())
			if err := e.L.DoString(`wraith.schedule(function()
	wraith.notify("kept")
end)`); err != nil {
				t.Fatal(err)
			}
			before, serial, functions := e.cloneScheduler(), e.serial, len(e.functions)
			source := fmt.Sprintf(`local ok, err = pcall(wraith.schedule, function() end, %s)
assert(not ok and type(err) == "string")`, options)
			if err := e.L.DoString(source); err != nil {
				t.Fatal(err)
			}
			if e.serial != serial || len(e.functions) != functions || !reflect.DeepEqual(before, e.cloneScheduler()) {
				t.Fatal("invalid options changed scheduler allocations")
			}
		})
	}
}

// TestScheduleOptionsPreserveOptionalAndTrailingArguments runs every compatible option form.
func TestScheduleOptionsPreserveOptionalAndTrailingArguments(t *testing.T) {
	for _, suffix := range []string{"", ", nil", ", {}", ", { detached = false }", ", { detached = true }", ", nil, 'ignored'", ", { detached = true }, 'ignored'"} {
		t.Run(suffix, func(t *testing.T) {
			r := openTestRuntime(t, fmt.Sprintf(`assert(wraith.capabilities.detached_scheduling)
wraith.commands.create("queue", function()
	wraith.schedule(function(ctx)
		assert(ctx.prompt == "current" and ctx.invocation == nil)
		wraith.notify("ran")
	end%s)
end)`, suffix))
			result := submitManagerCommand(t, r, "queue", "")
			if result.Err != nil || len(result.Effects) != 1 || result.Effects[0].Name != "schedule.callback" {
				t.Fatalf("schedule admission: %+v", result)
			}
			pending, err := r.Submit(result.Effects[0].Argument, "", map[string]any{"prompt": "current"}, r.Manifest().Config)
			if err != nil {
				t.Fatal(err)
			}
			completed := receiveResult(t, pending)
			if completed.Err != nil || completed.Invocation != "" || len(completed.Effects) != 1 || completed.Effects[0].Argument != "ran" {
				t.Fatalf("scheduled callback: %+v", completed)
			}
		})
	}
}
