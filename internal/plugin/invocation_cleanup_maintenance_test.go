package plugin

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	lua "github.com/yuin/gopher-lua"
)

// TestDeferredCleanupConversionReleasesOriginalAuthority retains only the owned cleanup obligation.
func TestDeferredCleanupConversionReleasesOriginalAuthority(t *testing.T) {
	for _, test := range []struct {
		reason string
		err    error
	}{
		{"completed", nil},
		{"failed", errors.New("private provider error")},
		{"canceled", context.Canceled},
		{"expired", context.DeadlineExceeded},
		{"released", errInvocationOwnerRetired},
	} {
		t.Run(test.reason, func(t *testing.T) {
			e, call, _ := deferredFixture(t)
			callback := e.L.NewFunction(func(*lua.LState) int {
				t.Error("continuation executed during maintenance")
				return 0
			})
			cleanup := e.L.NewFunction(func(*lua.LState) int {
				t.Error("cleanup executed during maintenance")
				return 0
			})
			id, err := e.stageDeferred(call.ID, callback, cleanup)
			if err != nil {
				t.Fatal(err)
			}
			held := e.scheduled[id]
			e.maintainDeferred()
			if !reflect.DeepEqual(e.scheduled[id], held) {
				t.Fatal("live hold changed before native settlement")
			}

			if err := e.invocations.finish(call.ID, nil, test.err); err != nil {
				t.Fatal(err)
			}
			e.maintainDeferred()
			cleanupID := strings.Replace(id, "lua.schedule.", "lua.cleanup.", 1)
			converted, exists := e.scheduled[cleanupID]
			if _, old := e.scheduled[id]; old || !exists || len(e.scheduled) != 1 {
				t.Fatal("conversion lost or duplicated its reserved scheduler slot")
			}
			if converted.function != cleanup || converted.owner != held.owner || converted.invocation != "" || converted.deferred.lease != held.deferred.lease {
				t.Fatalf("cleanup identity changed: %+v", converted)
			}
			if converted.deferred.phase != deferredCleanup || converted.deferred.reason != test.reason || converted.deferred.cleanup != nil || !reflect.DeepEqual(converted.deferred.start, InvocationStart{}) {
				t.Fatalf("cleanup retained original request data or callback: %+v", converted.deferred)
			}
			if len(e.generations) != 0 {
				t.Fatal("terminal generation count survived conversion")
			}

			e.maintainDeferred()
			select {
			case <-e.invocations.settled:
			default:
			}
			notice := receiveInvocationNotice(t, e.invocations)
			if notice.ID != cleanupID || notice.Delivery != InvocationCleanup {
				t.Fatalf("unexpected cleanup delivery: %+v", notice)
			}
			select {
			case <-e.invocations.settled:
			case <-time.After(3 * time.Second):
				t.Fatal("cleanup delivery did not release notice capacity")
			}
			e.maintainDeferred()
			if !reflect.DeepEqual(e.scheduled[cleanupID], converted) {
				t.Fatal("delivered cleanup released its obligation before actor consumption")
			}
			e.invocations.mu.Lock()
			pending := len(e.invocations.startQueue)
			e.invocations.mu.Unlock()
			if pending != 0 {
				t.Fatal("repeated maintenance issued duplicate cleanup notices")
			}
		})
	}
}

// TestDeferredMaintenancePrunesConsumedTerminalGenerations preserves live counts without pending continuations.
func TestDeferredMaintenancePrunesConsumedTerminalGenerations(t *testing.T) {
	for _, release := range []bool{false, true} {
		t.Run(map[bool]string{false: "finished", true: "released"}[release], func(t *testing.T) {
			e, call, _ := deferredFixture(t)
			r := deferredActor(t, e)
			id, err := e.stageDeferred(call.ID, e.L.NewFunction(func(*lua.LState) int { return 0 }), nil)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := e.resumeDeferred(id); err != nil {
				t.Fatal(err)
			}
			result := invokeDeferredRequest(t, e, r, id, call.ID, nil)
			if result.Err != nil || len(e.scheduled) != 0 {
				t.Fatalf("continuation was not consumed: %+v", result)
			}
			e.maintainDeferred()
			if e.generations[call.ID] != 1 || !r.InvocationValid(call.ID) {
				t.Fatal("maintenance forgot a live consumed generation")
			}

			if release {
				call.Close()
			} else if err := e.invocations.finish(call.ID, nil, nil); err != nil {
				t.Fatal(err)
			}
			e.maintainDeferred()
			if len(e.generations) != 0 || len(e.scheduled) != 0 {
				t.Fatal("terminal generation without a pending slot was retained")
			}
		})
	}
}

// TestDeferredCleanupWithoutHandlerFreesItsReservation creates no native cleanup delivery.
func TestDeferredCleanupWithoutHandlerFreesItsReservation(t *testing.T) {
	e, call, _ := deferredFixture(t)
	if _, err := e.stageDeferred(call.ID, e.L.NewFunction(func(*lua.LState) int { return 0 }), nil); err != nil {
		t.Fatal(err)
	}
	call.Close()
	e.maintainDeferred()
	if len(e.scheduled) != 0 || len(e.generations) != 0 {
		t.Fatal("handlerless terminal work retained scheduler capacity")
	}
	e.invocations.mu.Lock()
	defer e.invocations.mu.Unlock()
	if len(e.invocations.startQueue) != 0 {
		t.Fatal("handlerless work emitted a cleanup notice")
	}
}
