package plugin

import (
	"reflect"
	"testing"
)

// TestDeferredAPIMalformedCallsKeepPureAndMetadataViolations records forbidden API use before caught argument
// validation.
func TestDeferredAPIMalformedCallsKeepPureAndMetadataViolations(t *testing.T) {
	for _, scope := range []string{"pure", "metadata"} {
		for _, operation := range []string{"defer", "resume", "cancel_deferred"} {
			t.Run(scope+"/"+operation, func(t *testing.T) {
				e, _, _ := deferredFixture(t)
				if err := e.L.DoString("captured = wraith.invocation." + operation); err != nil {
					t.Fatal(err)
				}
				if scope == "pure" {
					e.pureHook = true
				} else {
					e.moduleResolving = []string{"metadata"}
				}
				before := e.captureRegistry()
				if err := e.L.DoString("assert(not pcall(captured))"); err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(before, e.captureRegistry()) || scope == "pure" && e.hookViolation == nil || scope == "metadata" && e.moduleViolation == nil {
					t.Fatal("caught malformed call bypassed its enclosing guard or mutated state")
				}
			})
		}
	}
}
