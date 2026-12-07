package plugin

import (
	"fmt"
	"reflect"
	"testing"

	lua "github.com/yuin/gopher-lua"
)

// TestDeferredAPIRejectsMalformedCallsBeforeAllocation checks installed wrappers against real native authority.
func TestDeferredAPIRejectsMalformedCallsBeforeAllocation(t *testing.T) {
	for _, expression := range []string{
		`defer()`, `defer(id)`, `defer(1, callback)`, `defer({}, callback)`,
		`defer(id, nil)`, `defer(id, setmetatable({}, { __call = callback }))`,
		`defer(id, callback, true)`, `defer(id, callback, "cleanup")`,
		`defer(id, callback, setmetatable({}, {}))`, `defer(id, callback, { unknown = true })`,
		`defer(id, callback, { [1] = callback })`, `defer(id, callback, { cleanup = true })`,
		`defer(id, callback, { cleanup = setmetatable({}, { __call = callback }) })`,
		`defer(id, callback, nil, nil)`,
		`resume()`, `resume(1)`, `resume({})`, `resume("missing", nil)`,
		`cancel_deferred()`, `cancel_deferred(1)`, `cancel_deferred({})`, `cancel_deferred("missing", nil)`,
	} {
		t.Run(expression, func(t *testing.T) {
			e, call, _ := deferredFixture(t)
			e.L.SetGlobal("id", lua.LString(call.ID))
			if err := e.L.DoString(`defer = wraith.invocation.defer
resume = wraith.invocation.resume
cancel_deferred = wraith.invocation.cancel_deferred
callback = function() end`); err != nil {
				t.Fatal(err)
			}
			before := e.captureRegistry()
			source := fmt.Sprintf(`local ok, err = pcall(function()
	%s
end)
assert(not ok and type(err) == "string")`, expression)
			if err := e.L.DoString(source); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(e.captureRegistry(), before) || !e.invocations.valid(call.ID) {
				t.Fatal("malformed public call allocated state or changed native authority")
			}
		})
	}
}

// TestDeferredAPIOptionalCleanup preserves omission and nil while retaining real function values.
func TestDeferredAPIOptionalCleanup(t *testing.T) {
	for _, suffix := range []string{"", ", nil", ", {}", ", { cleanup = nil }", ", { cleanup = callback }"} {
		t.Run(suffix, func(t *testing.T) {
			e, call, _ := deferredFixture(t)
			e.L.SetGlobal("id", lua.LString(call.ID))
			if err := e.L.DoString(`callback = function() end
handle = wraith.invocation.defer(id, callback` + suffix + `)
assert(type(handle) == "string" and #handle > 0)
assert(wraith.invocation.resume("missing") == false)
assert(wraith.invocation.cancel_deferred("missing") == false)`); err != nil {
				t.Fatal(err)
			}
			handle := string(e.L.GetGlobal("handle").(lua.LString))
			held, ok := e.scheduled[handle]
			if !ok || held.function != e.L.GetGlobal("callback") || held.deferred.start.ID != call.ID || held.deferred.phase != deferredHeld {
				t.Fatal("public defer did not retain its callback and original request")
			}
			if (held.deferred.cleanup != nil) != (suffix == ", { cleanup = callback }") || e.generations[call.ID] != 1 || !e.dirty || len(e.effects) != 0 {
				t.Fatal("optional cleanup changed capture or publication semantics")
			}
		})
	}
}

// TestDeferredAPICapturedReferencesRetainGuards refuses even unknown handles through saved public functions.
func TestDeferredAPICapturedReferencesRetainGuards(t *testing.T) {
	for _, guard := range []string{"bootstrap", "teardown", "metadata", "pure"} {
		for _, operation := range []string{"defer", "resume", "cancel_deferred"} {
			t.Run(guard+"/"+operation, func(t *testing.T) {
				e, call, _ := deferredFixture(t)
				e.L.SetGlobal("id", lua.LString(call.ID))
				if err := e.L.DoString("captured = wraith.invocation." + operation); err != nil {
					t.Fatal(err)
				}
				switch guard {
				case "bootstrap":
					e.setup = true
				case "teardown":
					e.closing = true
				case "metadata":
					e.moduleResolving = []string{"catalog"}
				case "pure":
					e.pureHook = true
				}
				before := e.captureRegistry()
				arguments := `"missing"`
				if operation == "defer" {
					arguments = "id, function() end"
				}
				if err := e.L.DoString("assert(not pcall(captured, " + arguments + "))"); err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(before, e.captureRegistry()) || guard == "pure" && e.hookViolation == nil {
					t.Fatal("captured API bypassed its guard or lost a caught pure-hook violation")
				}
			})
		}
	}
}
