package plugin

import (
	"encoding/json"
	"reflect"
	"testing"
)

// TestManagerPatternEventRejectedAdmissionDiscardsReservation rolls back workers when receipt publication is rejected.
func TestManagerPatternEventRejectedAdmissionDiscardsReservation(t *testing.T) {
	r := openPatternRuntime(t, patternDeclarations, false)
	observed := submitPatternEvent(t, r, new("src/file"), "arrival")
	if observed.Err != nil || observed.Manifest == nil || len(observed.Effects) != 1 || observed.Effects[0].Name != "resource.activate" {
		t.Fatalf("event reservation: %+v", observed)
	}
	id := observed.Effects[0].Argument
	if err := r.Acknowledge(observed.Revision, false); err != nil {
		t.Fatal(err)
	}
	if _, err := r.services.Status(id, "config"); err == nil {
		t.Fatal("rejected occurrence retained matcher")
	}
	managerCommand(t, r, "inspect", "0")
	retry := submitManagerCommand(t, r, "retry", "")
	if retry.Err != nil || len(retry.Effects) != 0 {
		t.Fatalf("rejected occurrence retried: %+v", retry)
	}
}

// TestManagerPatternEventReceiptCapacityRollsBackWorker keeps resource admission atomic at the shared receipt limit.
func TestManagerPatternEventReceiptCapacityRollsBackWorker(t *testing.T) {
	r := openPatternRuntime(t, patternDeclarations, false)
	for range 16 {
		observed := submitPatternEvent(t, r, new("src/file"), "arrival")
		if observed.Err != nil || observed.Manifest == nil {
			t.Fatalf("event reservation: %+v", observed)
		}
		if err := r.Acknowledge(observed.Revision, true); err != nil {
			t.Fatal(err)
		}
	}
	managerCommand(t, r, "inspect", "16")
	overflow := submitPatternEvent(t, r, new("src/file"), "overflow")
	if overflow.Manifest != nil || len(overflow.Effects) != 0 || overflow.Err == nil && len(r.Diagnostics()) == 0 {
		t.Fatalf("receipt overflow was not rolled back: %+v", overflow)
	}
	managerCommand(t, r, "inspect", "16")
	r.services.mu.Lock()
	retained := len(r.services.records)
	r.services.mu.Unlock()
	if retained != 16 {
		t.Fatalf("receipt overflow retained %d resources, want 16", retained)
	}
	acceptPatternResult(t, r, submitManagerCommand(t, r, "cancel", ""))
	managerCommand(t, r, "inspect", "0")
}

// TestManagerPatternEventOccurrencesKeepSeparateReceipts preserves both original payloads under reverse completion
// delivery.
func TestManagerPatternEventOccurrencesKeepSeparateReceipts(t *testing.T) {
	r := openPatternRuntime(t, patternDeclarations, false)
	before := managerCommand(t, r, "subscriber", "")
	if len(before.Effects) != 1 {
		t.Fatalf("subscriber snapshot: %+v", before)
	}
	var baseline []any
	if err := json.Unmarshal([]byte(before.Effects[0].Argument), &baseline); err != nil {
		t.Fatal(err)
	}
	ids := make(map[string]string)
	for _, label := range []string{"first", "second"} {
		observed := submitPatternEvent(t, r, new("src/file"), label)
		if len(observed.Effects) != 1 || observed.Effects[0].Name != "resource.activate" {
			t.Fatalf("occurrence reservation: %+v", observed)
		}
		ids[label] = observed.Effects[0].Argument
		acceptPatternResult(t, r, observed)
	}
	managerCommand(t, r, "subscriber", "")
	completed := make(map[string]ResourceEvent)
	for range 2 {
		event := receiveResource(t, r)
		completed[event.ID] = event
	}
	current := map[string]any{"target": "original", "session": map[string]any{"id": "session"}}
	notices := make(map[string]bool)
	for _, expected := range []string{"second", "first"} {
		event, ok := completed[ids[expected]]
		if !ok {
			t.Fatalf("missing completion for %s", expected)
		}
		pending, err := r.SubmitResource(event, current, r.Manifest().Config)
		if err != nil {
			t.Fatal(err)
		}
		result := drivePatternReceipt(t, r, receiveResult(t, pending), current)
		notice := patternNotice(t, result)
		if !reflect.DeepEqual(notice["observed"], baseline) || len(baseline) != 2 {
			t.Fatalf("original subscriber snapshot changed: %+v", notice)
		}
		label, ok := notice["data"].(string)
		if !ok || notices[label] || label != expected {
			t.Fatalf("occurrences shared payload or replayed twice: %+v", notice)
		}
		notices[label] = true
		acceptPatternResult(t, r, result)
	}
	if !notices["first"] || !notices["second"] {
		t.Fatalf("lost original occurrence: %+v", notices)
	}
	managerCommand(t, r, "inspect", "0")
}

// TestManagerPatternEventSkipsIneligiblePackages avoids reserving workers for loaded or unavailable cohorts.
func TestManagerPatternEventSkipsIneligiblePackages(t *testing.T) {
	for _, state := range []string{"loaded", "unmanaged"} {
		t.Run(state, func(t *testing.T) {
			r := openPatternRuntime(t, patternDeclarations, false)
			managerCommand(t, r, "eligibility", state)
			result := submitPatternEvent(t, r, new("src/file"), "arrival")
			if result.Err != nil || result.Manifest != nil || len(result.Effects) != 0 || len(r.Diagnostics()) != 0 {
				t.Fatalf("ineligible cohort admitted: %+v", result)
			}
			managerCommand(t, r, "inspect", "0")
			r.services.mu.Lock()
			retained := len(r.services.records)
			r.services.mu.Unlock()
			if retained != 0 {
				t.Fatalf("ineligible event retained %d workers", retained)
			}
		})
	}
}
