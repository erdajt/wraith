package plugin

import (
	"fmt"
	"strings"
	"testing"

	lua "github.com/yuin/gopher-lua"
)

// TestDeferredActorRejectsConflictingTerminalReply validates real callback output before publication.
func TestDeferredActorRejectsConflictingTerminalReply(t *testing.T) {
	for _, operation := range []string{"defer", "resume", "cancel"} {
		for _, first := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/terminal-first=%t", operation, first), func(t *testing.T) {
				e, call, _ := deferredFixture(t)
				installDeferredTestAdapters(e)
				if operation != "defer" {
					id, err := e.stageDeferred(call.ID, e.L.NewFunction(func(*lua.LState) int { return 0 }), nil)
					if err != nil {
						t.Fatal(err)
					}
					e.L.SetGlobal("target_handle", lua.LString(id))
				}
				transition := "hold_private(function() end)"
				if operation != "defer" {
					transition = operation + "_private(target_handle)"
				}
				terminal := `wraith.invocation.fail(ctx.invocation.id, "finished")`
				body := transition + "\n" + terminal
				if first {
					body = terminal + "\n" + transition
				}
				callback := e.callback(e.L, deferredFunction(t, e, "return function(ctx)\n"+body+"\nend"))
				result := invokeDeferredRequest(t, e, deferredActor(t, e), callback, call.ID, nil)
				if result.Err == nil || !strings.Contains(result.Err.Error(), "conflicts") || result.Manifest != nil || len(result.Effects) != 0 || e.invocations.valid(call.ID) {
					t.Fatalf("mixed callback escaped validation: %+v", result)
				}
			})
		}
	}
}

// TestDeferredObserversRollbackOnlyTheConflictingListener preserves accepted earlier effects in both orders.
func TestDeferredObserversRollbackOnlyTheConflictingListener(t *testing.T) {
	for _, first := range []bool{false, true} {
		t.Run(fmt.Sprintf("terminal-first=%t", first), func(t *testing.T) {
			e, call, _ := deferredFixture(t)
			installDeferredTestAdapters(e)
			e.L.SetGlobal("terminal_first", lua.LBool(first))
			if err := e.L.DoString(`local function terminal(ctx)
	wraith.invocation.finish(ctx.invocation.id, {})
end
local function hold()
	hold_private(function() end)
end
wraith.events.on("response_finished", function(ctx)
	wraith.notify("first")
	if terminal_first then
		terminal(ctx)
	else
		hold()
	end
end)
wraith.events.on("response_finished", function(ctx)
	wraith.notify("discarded")
	if terminal_first then
		hold()
	else
		terminal(ctx)
	end
end)
wraith.events.on("response_finished", function()
	wraith.notify("last")
end)`); err != nil {
				t.Fatal(err)
			}
			result := e.invoke(t.Context(), request{event: "response_finished", invocationID: call.ID, data: []byte(`{}`), config: e.manifest.Config})
			if result.Err != nil || len(e.observerErrors) != 1 || !strings.Contains(e.observerErrors[0].Error(), "conflicts") {
				t.Fatalf("isolated validation: %+v %v", result, e.observerErrors)
			}
			var notices []string
			for _, effect := range result.Effects {
				if effect.Name == "notify" {
					notices = append(notices, effect.Argument)
				}
			}
			if strings.Join(notices, ",") != "first,last" || len(e.scheduled) != map[bool]int{false: 1, true: 0}[first] || !e.invocations.valid(call.ID) {
				t.Fatalf("conflicting observer damaged earlier work: %+v", result)
			}
		})
	}
}

// TestDeferredNewCallbackClearsOldTouches lets a later callback finish an accepted hold's request.
func TestDeferredNewCallbackClearsOldTouches(t *testing.T) {
	e, call, _ := deferredFixture(t)
	installDeferredTestAdapters(e)
	callback := e.callback(e.L, deferredFunction(t, e, `return function()
	hold_private(function() end)
end`))
	if err := e.L.DoString(`wraith.commands.create("finishlater", function(ctx)
	wraith.invocation.finish(ctx.invocation.id, {})
end)`); err != nil {
		t.Fatal(err)
	}
	finish := e.manifest.Commands[0].Callback
	r := deferredActor(t, e)
	result := invokeDeferredRequest(t, e, r, callback, call.ID, nil)
	if result.Err != nil || result.Manifest == nil {
		t.Fatalf("birth: %+v", result)
	}
	publishDeferredResult(t, e, r, true, nil)
	result = invokeDeferredRequest(t, e, r, finish, call.ID, nil)
	if result.Err != nil || result.Manifest != nil || len(result.Effects) != 1 || result.Effects[0].Name != "invocation.reply" || len(e.deferredTouched) != 0 {
		t.Fatalf("earlier touches poisoned independent callback: %+v", result)
	}
}
