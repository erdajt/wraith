package plugin

import (
	"context"
	"testing"
)

// TestCleanupFailureConsumesBeforeRollback cannot resurrect cleanup or settle an unrelated live request.
func TestCleanupFailureConsumesBeforeRollback(t *testing.T) {
	for _, failure := range []string{"callback error", "timeout", "invalid snapshot"} {
		t.Run(failure, func(t *testing.T) {
			source := `return function()
	error("cleanup failed")
end`
			if failure == "timeout" {
				source = `return function()
	while true do
	end
end`
			}
			e, r, _, start := cleanupFixture(t, source)
			other, err := e.invocations.begin(t.Context(), InvocationRequest{})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(other.Close)
			result := invokeCleanupNotice(t, e, r, start, nil, func(req *request) {
				req.invocationID = other.ID
				if failure == "invalid snapshot" {
					req.data = []byte("{")
				}
			})
			if result.Err == nil || result.Invocation != "" || len(result.Effects) != 0 || result.Manifest != nil || !r.InvocationValid(other.ID) {
				t.Fatalf("cleanup error changed request authority: %+v", result)
			}
			if _, exists := e.scheduled[start.ID]; exists {
				t.Fatal("failed cleanup was restored by callback rollback")
			}
			if failure == "timeout" && e.L.Context().Err() != context.DeadlineExceeded {
				t.Fatalf("cleanup did not use its bounded callback deadline: %v", e.L.Context().Err())
			}
			duplicate := invokeCleanupNotice(t, e, r, start, nil, nil)
			if duplicate.Err != nil || len(duplicate.Effects) != 0 {
				t.Fatalf("failed cleanup ran twice: %+v", duplicate)
			}
		})
	}
}

// TestCleanupPublicationNeverRestoresConsumedIdentity rolls back only changes created by cleanup itself.
func TestCleanupPublicationNeverRestoresConsumedIdentity(t *testing.T) {
	for _, accepted := range []bool{false, true} {
		t.Run(map[bool]string{false: "rejected", true: "accepted"}[accepted], func(t *testing.T) {
			e, r, _, start := cleanupFixture(t, `return function()
	wraith.commands.create("aftercleanup", function()
		wraith.notify("registered")
	end)
	wraith.schedule(function()
		wraith.notify("child")
	end)
end`)
			result := invokeCleanupNotice(t, e, r, start, nil, nil)
			if result.Err != nil || result.Manifest == nil || len(result.Effects) != 1 || result.Effects[0].Invocation != "" {
				t.Fatalf("cleanup could not stage ordinary owned changes: %+v", result)
			}
			childID := result.Effects[0].Argument
			publishDeferredResult(t, e, r, accepted, nil)
			if _, exists := e.scheduled[start.ID]; exists {
				t.Fatal("publication restored already-consumed cleanup")
			}
			_, registered := r.Manifest().LookupCommand("aftercleanup")
			child, exists := e.scheduled[childID]
			if registered != accepted || exists != accepted || exists && child.invocation != "" {
				t.Fatal("publication retained rejected work or inherited finished native authority")
			}
			if accepted {
				result := invokeDeferredRequest(t, e, r, childID, "", nil)
				if result.Err != nil || result.Invocation != "" || len(result.Effects) != 1 || result.Effects[0].Argument != "child" {
					t.Fatalf("cleanup child did not survive native request settlement: %+v", result)
				}
			}
		})
	}
}
