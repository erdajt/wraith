package plugin

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// TestManagerPatternEventRetriesConsumption keeps completed matches until publication or explicit cancellation.
func TestManagerPatternEventRetriesConsumption(t *testing.T) {
	for _, mode := range []string{"rejected publication", "target changed", "session changed", "selected replaced", "unselected replaced", "cancelled"} {
		t.Run(mode, func(t *testing.T) {
			r := openPatternRuntime(t, patternDeclarations, false)
			observed := submitPatternEvent(t, r, new("src/main.go"), "arrival")
			acceptPatternResult(t, r, observed)
			current := map[string]any{"target": "original", "session": map[string]any{"id": "session"}}
			switch mode {
			case "target changed":
				current["target"] = "other"
			case "session changed":
				current["session"] = map[string]any{"id": "other"}
			case "selected replaced":
				managerCommand(t, r, "replace", "first")
			case "unselected replaced":
				managerCommand(t, r, "replace", "second")
			case "cancelled":
				cancelled := submitManagerCommand(t, r, "cancel", "")
				acceptPatternResult(t, r, cancelled)
				managerCommand(t, r, "inspect", "0")
				retry := submitManagerCommand(t, r, "retry", "")
				if retry.Err != nil || len(retry.Effects) != 0 {
					t.Fatalf("cancelled occurrence retried: %+v", retry)
				}
				return
			}
			result := completePatternEvent(t, r, current)
			switch mode {
			case "target changed", "session changed", "selected replaced":
				if result.Err == nil || !strings.Contains(result.Err.Error(), "changed") || result.Manifest != nil || len(result.Effects) != 0 {
					t.Fatalf("stale occurrence escaped rollback: %+v", result)
				}
			case "rejected publication":
				patternNotice(t, result)
				if result.Manifest == nil {
					t.Fatal("consumption did not stage receipt removal")
				}
				if err := r.Acknowledge(result.Revision, false); err != nil {
					t.Fatal(err)
				}
			default:
				patternNotice(t, result)
				acceptPatternResult(t, r, result)
				managerCommand(t, r, "inspect", "0")
				return
			}
			managerCommand(t, r, "inspect", "1")
			if mode == "selected replaced" {
				acceptPatternResult(t, r, submitManagerCommand(t, r, "cancel", ""))
				managerCommand(t, r, "inspect", "0")
				return
			}
			current["target"], current["session"] = "original", map[string]any{"id": "session"}
			retry := drivePatternReceipt(t, r, submitManagerCommand(t, r, "retry", ""), current)
			patternNotice(t, retry)
			acceptPatternResult(t, r, retry)
			managerCommand(t, r, "inspect", "0")
		})
	}
}

// TestManagerPatternEventFailuresConsumeWholeOccurrence avoids activating unconditional members after worker failure.
func TestManagerPatternEventFailuresConsumeWholeOccurrence(t *testing.T) {
	declarations := `{ { name = "first", event = { "test.pattern" } }, { name = "second", event = { { event = "test.pattern", pattern = "*" } } } }`
	for _, mode := range []string{"worker error", "missing results", "wrong count", "wrong type", "cancelled worker"} {
		t.Run(mode, func(t *testing.T) {
			r := openPatternRuntime(t, declarations, true)
			observed := submitPatternEvent(t, r, new("subject"), "arrival")
			if observed.Err != nil || len(observed.Effects) != 1 || observed.Effects[0].Name != "resource.activate" {
				t.Fatalf("worker reservation: %+v", observed)
			}
			id := observed.Effects[0].Argument
			r.services.mu.Lock()
			r.services.records[id].work = func(ctx context.Context, sink *resourceSink) resourceResult {
				switch mode {
				case "worker error":
					return resourceResult{Err: errors.New("matcher failed")}
				case "missing results":
					return resourceResult{Data: map[string]any{}}
				case "wrong count":
					return resourceResult{Data: map[string]any{"matches": []any{true, true}}}
				case "wrong type":
					return resourceResult{Data: map[string]any{"matches": []any{"true"}}}
				default:
					<-ctx.Done()
					return resourceResult{Err: ctx.Err()}
				}
			}
			r.services.mu.Unlock()
			acceptPatternResult(t, r, observed)
			if mode == "cancelled worker" {
				if err := r.services.Cancel(id, "config"); err != nil {
					t.Fatal(err)
				}
			}
			current := map[string]any{"target": "changed"}
			result := completePatternEvent(t, r, current)
			if mode == "missing results" || mode == "wrong count" || mode == "wrong type" {
				if result.Err != nil || len(result.Effects) != 0 {
					t.Fatalf("completed matcher bypassed startup: %+v", result)
				}
				result = drivePatternReceipt(t, r, submitManagerCommand(t, r, "finish", ""), current)
			}
			if result.Err != nil || result.Manifest == nil || len(result.Effects) != 2 || result.Effects[0].Name != "resource.release" || result.Effects[1].Name != "notify" || !strings.HasPrefix(result.Effects[1].Argument, "package event test.pattern:") {
				t.Fatalf("failed occurrence did not clean up atomically: %+v", result)
			}
			acceptPatternResult(t, r, result)
			managerCommand(t, r, "inspect", "0")
			if _, err := r.services.Status(id, "config"); err == nil {
				t.Fatal("failed matcher handle retained")
			}
		})
	}
}

// TestManagerPatternEventEmptySelectionConsumes ignores changed context when no activation is requested.
func TestManagerPatternEventEmptySelectionConsumes(t *testing.T) {
	r := openPatternRuntime(t, patternDeclarations, false)
	observed := submitPatternEvent(t, r, new("none"), "arrival")
	acceptPatternResult(t, r, observed)
	result := completePatternEvent(t, r, map[string]any{"target": "changed", "session": map[string]any{"id": "changed"}})
	if result.Err != nil || len(result.Effects) != 1 || result.Effects[0].Name != "resource.release" {
		t.Fatalf("empty cohort retained irrelevant context: %+v", result)
	}
	acceptPatternResult(t, r, result)
	managerCommand(t, r, "inspect", "0")
}
