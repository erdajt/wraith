package plugin

import (
	"math"
	"reflect"
	"testing"

	lua "github.com/yuin/gopher-lua"
)

// TestDeferredCaptureRefusalDoesNotAllocate preserves existing records and owner leases at each bound.
func TestDeferredCaptureRefusalDoesNotAllocate(t *testing.T) {
	for _, limit := range []string{"slots", "held", "queued", "canceling", "serial"} {
		t.Run(limit, func(t *testing.T) {
			e, call, _ := deferredFixture(t)
			callback := e.L.NewFunction(func(*lua.LState) int { return 0 })
			if limit == "slots" {
				if err := e.L.DoString(`for _ = 1, 128 do
	wraith.schedule(function() end)
end`); err != nil {
					t.Fatal(err)
				}
				e.owner = e.packages["other"].owner
			} else if limit == "serial" {
				e.serial = math.MaxUint64
			} else {
				id, err := e.stageDeferred(call.ID, callback, nil)
				if err != nil {
					t.Fatal(err)
				}
				if limit == "queued" {
					if _, err := e.resumeDeferred(id); err != nil {
						t.Fatal(err)
					}
				} else if limit == "canceling" {
					if _, err := e.cancelDeferred(id); err != nil {
						t.Fatal(err)
					}
				}
			}
			before, serial := e.captureRegistry(), e.serial
			if id, err := e.stageDeferred(call.ID, callback, nil); err == nil || id != "" {
				t.Fatalf("accepted %s overflow: %q %v", limit, id, err)
			}
			if e.serial != serial || !reflect.DeepEqual(e.captureRegistry(), before) || !e.invocations.valid(call.ID) {
				t.Fatal("capture refusal allocated or changed native authority")
			}
		})
	}
}

// TestDeferredGenerationCounterSurvivesAnEmptyScheduler exercises private lifetime accounting without actor claims.
func TestDeferredGenerationCounterSurvivesAnEmptyScheduler(t *testing.T) {
	e, call, _ := deferredFixture(t)
	callback := e.L.NewFunction(func(*lua.LState) int { return 0 })
	seen := map[string]bool{}
	for generation := 1; generation <= 8; generation++ {
		id, err := e.stageDeferred(call.ID, callback, nil)
		if err != nil || seen[id] || len(id) > 64 || e.generations[call.ID] != uint8(generation) {
			t.Fatalf("generation %d: %q %v", generation, id, err)
		}
		seen[id] = true
		delete(e.scheduled, id)
	}
	before, serial := e.captureRegistry(), e.serial
	if _, err := e.stageDeferred(call.ID, callback, nil); err == nil {
		t.Fatal("ninth private capture was accepted")
	}
	if !reflect.DeepEqual(e.captureRegistry(), before) || e.serial != serial || !e.invocations.valid(call.ID) {
		t.Fatal("generation refusal corrupted retained accounting or authority")
	}
}

// TestDeferredHandlesRemainRuntimeScoped distinguishes equal local serials without relying on random ordering.
func TestDeferredHandlesRemainRuntimeScoped(t *testing.T) {
	first, firstCall, _ := deferredFixture(t)
	second, secondCall, _ := deferredFixture(t)
	second.serial = first.serial
	a, err := first.stageDeferred(firstCall.ID, first.L.NewFunction(func(*lua.LState) int { return 0 }), nil)
	if err != nil {
		t.Fatal(err)
	}
	b, err := second.stageDeferred(secondCall.ID, second.L.NewFunction(func(*lua.LState) int { return 0 }), nil)
	if err != nil || a == b {
		t.Fatalf("runtime identities collided: %q %q %v", a, b, err)
	}
	before := second.captureRegistry()
	for _, transition := range []func(string) (bool, error){second.resumeDeferred, second.cancelDeferred} {
		if ok, err := transition(a); err != nil || ok {
			t.Fatalf("foreign runtime handle changed local work: %t %v", ok, err)
		}
	}
	if !reflect.DeepEqual(second.captureRegistry(), before) {
		t.Fatal("foreign runtime lookup mutated local state")
	}
}

// TestDeferredCaptureAcceptsFinalSlotAndSerial uses the actual shared scheduler at both inclusive limits.
func TestDeferredCaptureAcceptsFinalSlotAndSerial(t *testing.T) {
	e, call, _ := deferredFixture(t)
	if err := e.L.DoString(`for _ = 1, 127 do
	wraith.schedule(function() end)
end`); err != nil {
		t.Fatal(err)
	}
	e.serial = math.MaxUint64 - 1
	id, err := e.stageDeferred(call.ID, e.L.NewFunction(func(*lua.LState) int { return 0 }), nil)
	if err != nil || len(e.scheduled) != 128 || e.serial != math.MaxUint64 || len(id) > 62 {
		t.Fatalf("final slot and serial: %q %v", id, err)
	}
	e.effects = nil
	e.invocationID = ""
	if ok, err := e.resumeDeferred(id); err != nil || !ok || len(e.effects) != 1 || e.effects[0].Invocation != "" {
		t.Fatalf("ordinary producer could not resume final slot: %t %v", ok, err)
	}
}
