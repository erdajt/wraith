package plugin

import (
	"fmt"
	"testing"

	lua "github.com/yuin/gopher-lua"
)

// TestDeferredNestedValidationRestoresOnlyTheFailedCall catches mixed dispositions at export and setup boundaries.
func TestDeferredNestedValidationRestoresOnlyTheFailedCall(t *testing.T) {
	for _, setup := range []bool{false, true} {
		for _, first := range []bool{false, true} {
			t.Run(fmt.Sprintf("setup=%t/terminal-first=%t", setup, first), func(t *testing.T) {
				e, call, _ := deferredFixture(t)
				installDeferredTestAdapters(e)
				e.L.SetGlobal("setup_mode", lua.LBool(setup))
				e.L.SetGlobal("terminal_first", lua.LBool(first))
				if err := e.L.DoString(`local function conflict(options)
	if terminal_first then
		hold_private(function() end)
	else
		wraith.invocation.finish(options.id, {})
	end
	wraith.notify("discarded")
end
package.preload.nested = function()
	return {
		setup = setup_mode and conflict or function() end,
		run = conflict,
	}
end
if not setup_mode then
	wraith.plugins.load("nested")
end`); err != nil {
					t.Fatal(err)
				}
				callback := e.callback(e.L, deferredFunction(t, e, `return function(ctx)
	wraith.notify("before")
	if terminal_first then
		wraith.invocation.finish(ctx.invocation.id, {})
	else
		hold_private(function() end)
	end
	local ok, err = pcall(function()
		if setup_mode then
			wraith.plugins.load("nested", { id = ctx.invocation.id })
		else
			wraith.plugins.call("nested", "run", { id = ctx.invocation.id })
		end
	end)
	assert(not ok and tostring(err):find("conflicts", 1, true))
	wraith.notify("after")
end`))
				result := invokeDeferredRequest(t, e, deferredActor(t, e), callback, call.ID, nil)
				if result.Err != nil || !e.invocations.valid(call.ID) {
					t.Fatalf("caught nested failure escaped savepoint: %+v", result)
				}
				var notices []string
				for _, effect := range result.Effects {
					if effect.Name == "notify" {
						notices = append(notices, effect.Argument)
					}
				}
				wantHolds := 1
				if first {
					wantHolds = 0
				}
				if len(notices) != 2 || notices[0] != "before" || notices[1] != "after" || len(e.scheduled) != wantHolds || int(e.generations[call.ID]) != wantHolds || e.deferredTouched[call.ID] != !first {
					t.Fatalf("nested rollback damaged earlier effects or counters: %+v", result)
				}
				if e.loaded["nested"] == setup {
					t.Fatal("nested setup rejection changed the wrong package lifetime")
				}
			})
		}
	}
}
