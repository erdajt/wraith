package plugin

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"

	lua "github.com/yuin/gopher-lua"
)

// TestCleanupMaintenanceWaitsForPublication reconciles only the accepted continuation state.
func TestCleanupMaintenanceWaitsForPublication(t *testing.T) {
	for _, operation := range []string{"birth", "cancel", "close"} {
		for _, accepted := range []bool{false, true} {
			for _, canceled := range []bool{false, true} {
				if operation == "close" && canceled {
					continue
				}
				t.Run(fmt.Sprintf("%s/accept=%t/cancel=%t", operation, accepted, canceled), func(t *testing.T) {
					e, original, _ := deferredFixture(t)
					r := deferredActor(t, e)
					cleanup := deferredFunction(t, e, `return function()
	error("maintenance must not enter Lua")
end`)
					installDeferredTestAdapters(e)
					e.L.SetGlobal("cleanup_hold_private", e.L.NewFunction(func(L *lua.LState) int {
						id, err := e.stageDeferred(e.invocationID, L.CheckFunction(1), cleanup)
						if err != nil {
							L.RaiseError("%v", err)
						}
						L.Push(lua.LString(id))
						return 1
					}))

					body := "cleanup_handle = cleanup_hold_private(function() end)"
					invocation := original.ID
					if operation != "birth" {
						id, err := e.stageDeferred(original.ID, deferredFunction(t, e, `return function() end`), cleanup)
						if err != nil {
							t.Fatal(err)
						}
						e.L.SetGlobal("cleanup_handle", lua.LString(id))
						invocation = ""
						body = "assert(cancel_private(cleanup_handle))"
						if operation == "close" {
							body = `wraith.commands.create("checkpoint", function() end)`
						}
					}

					callback := e.callback(e.L, deferredFunction(t, e, "return function()\n"+body+"\nend"))
					result := invokeDeferredRequest(t, e, r, callback, invocation, nil)
					if result.Err != nil || result.Manifest == nil {
						t.Fatalf("staging failed: %+v", result)
					}
					id := e.L.GetGlobal("cleanup_handle").String()
					before := e.cloneScheduler()
					e.maintainDeferred()
					if !reflect.DeepEqual(e.schedulerState, before) {
						t.Fatal("maintenance changed unpublished scheduler state")
					}

					publishDeferredResult(t, e, r, accepted, func() {
						if operation == "close" {
							r.invocations.close()
						} else if canceled {
							r.AbortInvocation(original.ID, context.Canceled)
						}
					})
					e.maintainDeferred()

					cleanupID := strings.Replace(id, "lua.schedule.", "lua.cleanup.", 1)
					issued := operation != "close" && (operation != "birth" || accepted) && (canceled || operation == "cancel" && accepted)
					live := operation != "close" && !issued && !(operation == "birth" && !accepted)
					entry, exists := e.scheduled[cleanupID]
					if exists != issued || issued && (entry.deferred.phase != deferredCleanup || entry.deferred.reason != "canceled") {
						t.Fatal("publication issued the wrong cleanup obligation")
					}
					_, retained := e.scheduled[id]
					if retained != live || !live && e.generations[original.ID] != 0 {
						t.Fatal("publication retained rejected or terminal continuation state")
					}

					r.invocations.mu.Lock()
					count := 0
					for _, notice := range r.invocations.startQueue {
						if notice.Delivery == InvocationCleanup {
							count++
						}
					}
					r.invocations.mu.Unlock()
					if (count == 1) != issued || count > 1 {
						t.Fatal("publication leaked or duplicated a cleanup notice")
					}
				})
			}
		}
	}
}

// TestCleanupMaintenanceDefersTerminalReconciliation keeps rollback checks on the sole actor thread.
func TestCleanupMaintenanceDefersTerminalReconciliation(t *testing.T) {
	for _, closed := range []bool{false, true} {
		t.Run(fmt.Sprintf("closed=%t", closed), func(t *testing.T) {
			e, original, _ := deferredFixture(t)
			function := deferredFunction(t, e, `return function() end`)
			if _, err := e.stageDeferred(original.ID, function, function); err != nil {
				t.Fatal(err)
			}
			callback := e.callback(e.L, deferredFunction(t, e, `return function()
	wraith.commands.create("checkpoint", function() end)
end`))
			r := deferredActor(t, e)
			result := invokeDeferredRequest(t, e, r, callback, "", nil)
			if result.Err != nil || result.Manifest == nil {
				t.Fatalf("staging failed: %+v", result)
			}

			before := e.cloneScheduler()
			if closed {
				e.invocations.close()
			} else {
				r.AbortInvocation(original.ID, context.Canceled)
			}
			e.maintainDeferred()
			if !reflect.DeepEqual(e.schedulerState, before) {
				t.Fatal("terminal maintenance mutated an unpublished transaction")
			}
			publishDeferredResult(t, e, r, false, nil)
			e.maintainDeferred()
			if len(e.generations) != 0 || closed && len(e.scheduled) != 0 {
				t.Fatal("selected accepted state was not reconciled after publication")
			}
		})
	}
}
