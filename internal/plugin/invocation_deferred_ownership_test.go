package plugin

import (
	"context"
	"reflect"
	"testing"

	lua "github.com/yuin/gopher-lua"
)

// TestDeferredOwnershipRejectsForeignAndRetiredCreators keeps a live hold bound to its original lease.
func TestDeferredOwnershipRejectsForeignAndRetiredCreators(t *testing.T) {
	for _, state := range []string{"foreign", "retired", "terminal", "missing"} {
		t.Run(state, func(t *testing.T) {
			e, call, _ := deferredFixture(t)
			id, err := e.stageDeferred(call.ID, e.L.NewFunction(func(*lua.LState) int { return 0 }), nil)
			if err != nil {
				t.Fatal(err)
			}
			wantError := state == "foreign" || state == "retired"
			switch state {
			case "foreign":
				e.owner = e.packages["other"].owner
			case "retired":
				e.surfaces.RevokeOwner(e.owner)
			case "terminal":
				if err := e.invocations.finish(call.ID, nil, context.Canceled); err != nil {
					t.Fatal(err)
				}
			case "missing":
				id = "missing"
			}
			before := e.captureRegistry()
			for _, transition := range []func(string) (bool, error){e.resumeDeferred, e.cancelDeferred} {
				if ok, err := transition(id); ok || (err != nil) != wantError {
					t.Fatalf("%s authority: %t %v", state, ok, err)
				}
			}
			if !reflect.DeepEqual(e.captureRegistry(), before) {
				t.Fatal("refused authority changed deferred state")
			}
		})
	}
}

// TestDeferredGuardsApplyToEveryTransition rejects captured private operations before state mutation.
func TestDeferredGuardsApplyToEveryTransition(t *testing.T) {
	for _, guard := range []string{"bootstrap", "teardown", "pure", "metadata"} {
		for _, operation := range []string{"defer", "resume", "cancel"} {
			t.Run(guard+"/"+operation, func(t *testing.T) {
				e, call, _ := deferredFixture(t)
				callback := e.L.NewFunction(func(*lua.LState) int { return 0 })
				id, err := e.stageDeferred(call.ID, callback, nil)
				if err != nil {
					t.Fatal(err)
				}
				if operation == "defer" {
					delete(e.scheduled, id)
				}
				switch guard {
				case "bootstrap":
					e.setup = true
				case "teardown":
					e.closing = true
				case "pure":
					e.pureHook = true
				case "metadata":
					e.moduleResolving = []string{"catalog"}
				}
				before, serial := e.captureRegistry(), e.serial
				err = e.L.CallByParam(lua.P{Fn: e.L.NewFunction(func(L *lua.LState) int {
					var err error
					switch operation {
					case "defer":
						_, err = e.stageDeferred(call.ID, callback, nil)
					case "resume":
						_, err = e.resumeDeferred(id)
					case "cancel":
						_, err = e.cancelDeferred(id)
					}
					if err != nil {
						L.RaiseError("%v", err)
					}
					return 0
				}), Protect: true})
				if err == nil || e.serial != serial || !reflect.DeepEqual(e.captureRegistry(), before) {
					t.Fatalf("guarded operation changed state: %v", err)
				}
				if guard == "pure" && e.hookViolation == nil {
					t.Fatal("caught pure-hook refusal lost its violation")
				}
			})
		}
	}
}

// TestDeferredCaptureRequiresCurrentNativeAuthority refuses invalid inputs before allocating creator receipts.
func TestDeferredCaptureRequiresCurrentNativeAuthority(t *testing.T) {
	for _, input := range []string{"empty", "foreign", "callback", "canceled"} {
		t.Run(input, func(t *testing.T) {
			e, call, start := deferredFixture(t)
			id := call.ID
			callback := e.L.NewFunction(func(*lua.LState) int { return 0 })
			switch input {
			case "empty":
				id = ""
			case "foreign":
				other, err := e.invocations.begin(t.Context(), InvocationRequest{Binding: start.Binding, Data: start.Data})
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(other.Close)
				id = other.ID
			case "callback":
				callback = nil
			case "canceled":
				if err := e.invocations.finish(call.ID, nil, context.Canceled); err != nil {
					t.Fatal(err)
				}
			}
			before, serial := e.captureRegistry(), e.serial
			if handle, err := e.stageDeferred(id, callback, nil); err == nil || handle != "" {
				t.Fatalf("invalid capture accepted: %q %v", handle, err)
			}
			if e.serial != serial || !reflect.DeepEqual(e.captureRegistry(), before) {
				t.Fatal("invalid capture changed counters, records or leases")
			}
		})
	}
}
