package plugin

import (
	"reflect"
	"testing"

	lua "github.com/yuin/gopher-lua"
)

// TestDeferredMixedDispositionValidation isolates per-request conflicts in private savepoints.
func TestDeferredMixedDispositionValidation(t *testing.T) {
	for _, transition := range []string{"defer", "resume", "cancel"} {
		for _, reply := range []string{"finish", "fail", "emit", "unrelated"} {
			for _, first := range []bool{false, true} {
				t.Run(transition+"/"+reply+map[bool]string{true: "/reply-first", false: "/reply-last"}[first], func(t *testing.T) {
					e, call, _ := deferredFixture(t)
					callback := e.L.NewFunction(func(*lua.LState) int { return 0 })
					id := ""
					if transition != "defer" {
						var err error
						id, err = e.stageDeferred(call.ID, callback, nil)
						if err != nil {
							t.Fatal(err)
						}
					}
					e.deferredTouched = nil
					e.effects = []Effect{{Name: "notify", Argument: "earlier"}}
					before := e.captureRegistry()
					value := InvocationEffect{ID: call.ID, Kind: reply}
					if reply == "unrelated" {
						value.ID, value.Kind = "another-request", "finish"
					}
					effect := Effect{Name: "invocation.reply", Argument: value.ID, Data: value}
					if first {
						e.effects = append(e.effects, effect)
					}
					var err error
					switch transition {
					case "defer":
						_, err = e.stageDeferred(call.ID, callback, nil)
					case "resume":
						_, err = e.resumeDeferred(id)
					case "cancel":
						_, err = e.cancelDeferred(id)
					}
					if err != nil {
						t.Fatal(err)
					}
					if !first {
						e.effects = append(e.effects, effect)
					}
					wantError := reply == "finish" || reply == "fail"
					if err := e.validateDeferredEffects(); (err != nil) != wantError {
						t.Fatalf("mixed disposition: %v", err)
					}
					e.restoreRegistry(before)
					if err := e.validateDeferredEffects(); err != nil || len(e.deferredTouched) != 0 || len(e.effects) != 1 || e.effects[0].Argument != "earlier" || !e.invocations.valid(call.ID) {
						t.Fatalf("savepoint poisoned earlier state: %v", err)
					}
				})
			}
		}
	}
}

// TestDeferredRuntimeSetupUsesTransactionalOwner accepts runtime setup and retracts failed native lifetimes.
func TestDeferredRuntimeSetupUsesTransactionalOwner(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(map[bool]string{false: "accepted", true: "failed"}[fail], func(t *testing.T) {
			e, call, _ := deferredFixture(t)
			var handle, owner, lease string
			e.L.SetGlobal("capture_private", e.L.NewFunction(func(L *lua.LState) int {
				var err error
				handle, err = e.stageDeferred(call.ID, L.NewFunction(func(*lua.LState) int { return 0 }), nil)
				if err != nil {
					L.RaiseError("%v", err)
				}
				owner, lease = e.owner, e.scheduled[handle].deferred.lease
				return 0
			}))
			if err := e.L.DoString(`package.preload.born = function()
	return {
		setup = function(options)
			capture_private()
			if options.fail then
				error("setup failed")
			end
		end,
	}
end`); err != nil {
				t.Fatal(err)
			}
			before := e.captureRegistry()
			options := e.L.NewTable()
			options.RawSetString("fail", lua.LBool(fail))
			err := e.loadPlugin(e.L, "born", options, false, "born")
			if (err != nil) != fail || handle == "" || owner == before.packages["creator"].owner {
				t.Fatalf("runtime setup owner or result: %q %v", owner, err)
			}
			if fail {
				if !reflect.DeepEqual(e.schedulerState, before.schedulerState) || !reflect.DeepEqual(e.deferredTouched, before.deferredTouched) || e.surfaces.OwnerValid(owner, lease) || e.loaded["born"] {
					t.Fatal("failed setup retained a hold, count or lease")
				}
			} else if e.scheduled[handle].owner != e.packages["born"].owner || !e.surfaces.OwnerValid(owner, lease) || e.generations[call.ID] != 1 {
				t.Fatal("runtime setup did not retain its own staged lifetime")
			}
			if !e.invocations.valid(call.ID) {
				t.Fatal("runtime setup directly settled its caller")
			}
		})
	}
}

// TestDeferredRuntimeSetupCanCallLoadedCreator preserves the owner selected by a real package export.
func TestDeferredRuntimeSetupCanCallLoadedCreator(t *testing.T) {
	e, call, _ := deferredFixture(t)
	var handle string
	e.L.SetGlobal("capture_private", e.L.NewFunction(func(L *lua.LState) int {
		var err error
		handle, err = e.stageDeferred(call.ID, L.NewFunction(func(*lua.LState) int { return 0 }), nil)
		if err != nil {
			L.RaiseError("%v", err)
		}
		return 0
	}))
	if err := e.L.DoString(`package.preload.delegate = function()
	return {
		setup = function() end,
		hold = function()
			capture_private()
		end,
	}
end
wraith.plugins.load("delegate")
package.preload.startup = function()
	return {
		setup = function()
			wraith.plugins.call("delegate", "hold")
		end,
	}
end
wraith.plugins.load("startup")`); err != nil {
		t.Fatal(err)
	}
	if handle == "" || e.scheduled[handle].owner != e.packages["delegate"].owner || e.scheduled[handle].deferred.start.ID != call.ID {
		t.Fatal("runtime setup reassigned its loaded export's continuation")
	}
}
