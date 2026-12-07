package plugin

import (
	"reflect"
	"testing"
)

const patternDeclarations = `{ { name = "first", event = { { event = "test.pattern", pattern = { "", "src/*" } } } }, { name = "second", event = { { event = "test.pattern", pattern = "lib/*" } } } }`

// TestManagerPatternEventsSelect distinguishes explicit subjects from workerless exact-event activation.
func TestManagerPatternEventsSelect(t *testing.T) {
	for _, test := range []struct {
		name         string
		subject      *string
		declarations string
		names        []any
		worker       bool
	}{
		{"absent", nil, patternDeclarations, nil, false},
		{"empty", new(string), patternDeclarations, []any{"first"}, true},
		{"matching", new("src/main.go"), patternDeclarations, []any{"first"}, true},
		{"nonmatching", new("other"), patternDeclarations, nil, true},
		{"unconditional", nil, `{ { name = "first", event = { "test.pattern" } }, { name = "second", event = { { event = "test.pattern", pattern = "*" } } } }`, []any{"first"}, false},
		{"exact subject", new("src/main.go"), `{ { name = "first", event = { "test.pattern" } } }`, []any{"first"}, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			r := openPatternRuntime(t, test.declarations, false)
			data := map[string]any{"label": "original"}
			observed := submitPatternEvent(t, r, test.subject, data)
			if observed.Err != nil || len(r.Diagnostics()) != 0 {
				t.Fatalf("event admission: %+v, %v", observed, r.Diagnostics())
			}
			data["label"] = "changed"
			worker := false
			for _, effect := range observed.Effects {
				worker = worker || effect.Name == "resource.activate"
			}
			if worker != test.worker {
				t.Fatalf("worker = %t, want %t: %+v", worker, test.worker, observed)
			}
			current := map[string]any{"target": "original", "session": map[string]any{"id": "session"}, "match": "different current subject"}
			var result Result
			if worker {
				acceptPatternResult(t, r, observed)
				result = completePatternEvent(t, r, current)
			} else {
				result = drivePatternReceipt(t, r, observed, current)
			}
			if len(test.names) == 0 {
				if result.Err != nil {
					t.Fatal(result.Err)
				}
				for _, effect := range result.Effects {
					if effect.Name == "notify" {
						t.Fatalf("nonmatching event dispatched: %+v", result)
					}
				}
			} else {
				notice := patternNotice(t, result)
				if !reflect.DeepEqual(notice["names"], test.names) || notice["data"].(map[string]any)["label"] != "original" || notice["target"] != "original" || notice["session"] != "session" || notice["event"] != "test.pattern" {
					t.Fatalf("wrong captured occurrence: %+v", notice)
				}
				if notice["patterned"] != test.worker {
					t.Fatalf("wrong activation policy: %+v", notice)
				}
				if test.subject == nil {
					if notice["match"] != nil {
						t.Fatalf("absent match changed: %+v", notice)
					}
				} else if notice["match"] != *test.subject {
					t.Fatalf("match changed: %+v", notice)
				}
			}
			acceptPatternResult(t, r, result)
			managerCommand(t, r, "inspect", "0")
		})
	}
}

// TestManagerPatternEventsWaitForBothStartupAndMatching preserves selected grants in either completion order.
func TestManagerPatternEventsWaitForBothStartupAndMatching(t *testing.T) {
	for _, matcherFirst := range []bool{false, true} {
		t.Run(map[bool]string{false: "startup first", true: "matcher first"}[matcherFirst], func(t *testing.T) {
			r := openPatternRuntime(t, patternDeclarations, true)
			managerCommand(t, r, "remove", "first")
			observed := submitPatternEvent(t, r, new("src/main.go"), map[string]any{"label": "arrival"})
			if matcherFirst {
				acceptPatternResult(t, r, observed)
			} else if observed.Manifest != nil {
				if err := r.Acknowledge(observed.Revision, true); err != nil {
					t.Fatal(err)
				}
			}
			current := map[string]any{"target": "original", "session": map[string]any{"id": "session"}}
			if matcherFirst {
				waiting := completePatternEvent(t, r, current)
				if waiting.Err != nil || len(waiting.Effects) != 0 {
					t.Fatalf("matcher bypassed startup: %+v", waiting)
				}
				managerCommand(t, r, "inspect", "1")
			}
			managerCommand(t, r, "load", "first")
			finished := submitManagerCommand(t, r, "finish", "")
			result := drivePatternReceipt(t, r, finished, current)
			if !matcherFirst {
				if result.Err != nil || len(result.Effects) != 0 {
					t.Fatalf("startup bypassed matcher delivery: %+v", result)
				}
				for _, effect := range observed.Effects {
					if effect.Name == "resource.activate" {
						if err := r.Activate([]string{effect.Argument}); err != nil {
							t.Fatal(err)
						}
					}
				}
				result = completePatternEvent(t, r, current)
			}
			notice := patternNotice(t, result)
			if !reflect.DeepEqual(notice["names"], []any{"first"}) {
				t.Fatalf("wrong startup cohort: %+v", notice)
			}
			acceptPatternResult(t, r, result)
			managerCommand(t, r, "inspect", "0")
		})
	}
}
