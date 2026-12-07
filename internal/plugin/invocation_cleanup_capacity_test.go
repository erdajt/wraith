package plugin

import (
	"context"
	"fmt"
	"math"
	"reflect"
	"strings"
	"testing"

	lua "github.com/yuin/gopher-lua"
)

// TestCleanupConversionKeepsReservedSlotAndFinalSerial never needs a spare scheduler entry or another identity.
func TestCleanupConversionKeepsReservedSlotAndFinalSerial(t *testing.T) {
	for _, finalSerial := range []bool{false, true} {
		t.Run(map[bool]string{false: "full scheduler", true: "final serial"}[finalSerial], func(t *testing.T) {
			e, call, _ := deferredFixture(t)
			r := deferredActor(t, e)
			if err := e.L.DoString(`for _ = 1, 127 do
	wraith.schedule(function() end, { detached = true })
end`); err != nil {
				t.Fatal(err)
			}
			source := `return function()
	wraith.schedule(function() end)
end`
			if finalSerial {
				e.serial = math.MaxUint64 - 1
				source = `return function()
	wraith.notify("final cleanup")
end`
			}
			id, err := e.stageDeferred(call.ID, e.L.NewFunction(func(*lua.LState) int { return 0 }), deferredFunction(t, e, source))
			if err != nil {
				t.Fatal(err)
			}
			serial := e.serial
			call.Close()
			e.maintainDeferred()
			if len(e.scheduled) != 128 || e.serial != serial {
				t.Fatal("cleanup conversion needed extra scheduler capacity or serial")
			}
			start := receiveInvocationNotice(t, e.invocations)
			if start.ID != strings.Replace(id, "lua.schedule.", "lua.cleanup.", 1) || len(start.ID) > 61 {
				t.Fatalf("cleanup token changed at the serial boundary: %+v", start)
			}

			result := invokeCleanupNotice(t, e, r, start, nil, nil)
			if result.Err != nil || len(result.Effects) != 1 || result.Invocation != "" {
				t.Fatalf("reserved cleanup could not execute: %+v", result)
			}
			if finalSerial {
				if len(e.scheduled) != 127 || result.Effects[0].Argument != "final cleanup" {
					t.Fatal("final-serial cleanup retained its slot")
				}
			} else {
				child := e.scheduled[result.Effects[0].Argument]
				if len(e.scheduled) != 128 || child.function == nil || child.invocation != "" {
					t.Fatal("cleanup did not free its slot before allocating detached work")
				}
			}
		})
	}
}

// TestCleanupQueuePressureRetainsOriginalDebt converts only after native delivery capacity becomes available.
func TestCleanupQueuePressureRetainsOriginalDebt(t *testing.T) {
	e, call, _ := deferredFixture(t)
	callback := e.L.NewFunction(func(*lua.LState) int { return 0 })
	id, err := e.stageDeferred(call.ID, callback, callback)
	if err != nil {
		t.Fatal(err)
	}
	held := e.cloneScheduler().scheduled[id]
	for serial := 1; serial <= 128; serial++ {
		if err := e.invocations.enqueueCleanup(fmt.Sprintf("lua.cleanup.%s.%x", e.invocations.prefix, 1000+serial)); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.invocations.finish(call.ID, nil, context.Canceled); err != nil {
		t.Fatal(err)
	}
	e.maintainDeferred()
	if !reflect.DeepEqual(e.scheduled[id], held) || len(e.scheduled) != 1 {
		t.Fatal("queue refusal discarded original cleanup data or function")
	}

	e.invocations.removeCleanup(fmt.Sprintf("lua.cleanup.%s.%x", e.invocations.prefix, 1001))
	e.maintainDeferred()
	cleanupID := strings.Replace(id, "lua.schedule.", "lua.cleanup.", 1)
	if _, exists := e.scheduled[id]; exists || e.scheduled[cleanupID].deferred.phase != deferredCleanup {
		t.Fatal("released native capacity did not permit conversion")
	}
	e.invocations.mu.Lock()
	defer e.invocations.mu.Unlock()
	if len(e.invocations.startQueue) != 128 {
		t.Fatal("recovered conversion did not use exactly one notice slot")
	}
}

// TestClosedManagerMaintenanceKeepsOrdinarySchedules removes all deferred phases without Lua or live owner revocation.
func TestClosedManagerMaintenanceKeepsOrdinarySchedules(t *testing.T) {
	for _, phase := range []string{"held", "queued", "canceling", "issued"} {
		t.Run(phase, func(t *testing.T) {
			e, call, _ := deferredFixture(t)
			if err := e.L.DoString(`wraith.schedule(function() end, { detached = true })`); err != nil {
				t.Fatal(err)
			}
			ordinary := e.cloneScheduler().scheduled
			callback := e.L.NewFunction(func(*lua.LState) int {
				t.Error("closed manager entered Lua cleanup")
				return 0
			})
			id, err := e.stageDeferred(call.ID, callback, callback)
			if err != nil {
				t.Fatal(err)
			}
			switch phase {
			case "queued":
				_, err = e.resumeDeferred(id)
			case "canceling":
				_, err = e.cancelDeferred(id)
			case "issued":
				call.Close()
				e.maintainDeferred()
			}
			if err != nil {
				t.Fatal(err)
			}

			e.invocations.close()
			e.maintainDeferred()
			if !reflect.DeepEqual(e.scheduled, ordinary) || len(e.generations) != 0 {
				t.Fatal("closed maintenance retained deferred work or changed ordinary schedules")
			}
		})
	}
}

// TestCleanupCohortConvertsAllReservedSlots respects live native bounds while retaining a full terminal cohort.
func TestCleanupCohortConvertsAllReservedSlots(t *testing.T) {
	e, original, start := deferredFixture(t)
	r := deferredActor(t, e)
	callback := e.L.NewFunction(func(*lua.LState) int {
		t.Error("cohort maintenance entered Lua")
		return 0
	})
	var ids []string
	for index := range 128 {
		call := original
		if index != 0 {
			var err error
			call, err = r.BeginInvocation(t.Context(), InvocationRequest{Binding: start.Binding})
			if err != nil {
				t.Fatal(err)
			}
		}
		e.invocationID = call.ID
		id, err := e.stageDeferred(call.ID, callback, callback)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
		if err := e.invocations.finish(call.ID, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	serial := e.serial
	e.maintainDeferred()
	e.maintainDeferred()
	if len(e.scheduled) != 128 || len(e.generations) != 0 || e.serial != serial {
		t.Fatal("cohort conversion changed reserved capacity or retained terminal generations")
	}
	for _, id := range ids {
		entry := e.scheduled[strings.Replace(id, "lua.schedule.", "lua.cleanup.", 1)]
		if entry.deferred.phase != deferredCleanup || entry.deferred.reason != "completed" {
			t.Fatal("terminal cohort lost one cleanup identity")
		}
	}
	e.invocations.mu.Lock()
	defer e.invocations.mu.Unlock()
	if len(e.invocations.startQueue) != 128 {
		t.Fatal("cohort conversion duplicated or omitted native cleanup notices")
	}
}
