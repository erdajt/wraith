package plugin

import (
	"reflect"
	"testing"
)

// TestCleanupDispatchUsesOwnedReasonAndFreshWorkspace ignores mutable notice fields and unrelated authority.
func TestCleanupDispatchUsesOwnedReasonAndFreshWorkspace(t *testing.T) {
	e, r, original, start := cleanupFixture(t, `return function(...)
	assert(select("#", ...) == 1)
	assert((...) == "canceled")
	assert(wraith.prompt.get() == "fresh prompt")
	assert(wraith.session.get().id == "fresh session")
	wraith.notify("cleaned")
end`)
	other, err := e.invocations.begin(t.Context(), InvocationRequest{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(other.Close)
	start.Binding = InvocationBinding{Owner: "forged", Callback: "forged"}
	start.Data = []byte(`{"forged":true}`)
	snapshot := map[string]any{
		"prompt": "fresh prompt", "session": map[string]any{"id": "fresh session"},
		"invocation": map[string]any{"id": other.ID}, "custom": "kept",
	}

	result := invokeCleanupNotice(t, e, r, start, snapshot, func(req *request) {
		req.invocationID = other.ID
		snapshot["prompt"] = "changed after admission"
	})
	if result.Err != nil || result.Invocation != "" || len(result.Effects) != 1 || result.Effects[0].Argument != "cleaned" {
		t.Fatalf("cleanup dispatch: %+v", result)
	}
	if result.Effects[0].Invocation != "" || !r.InvocationValid(other.ID) || r.InvocationValid(original.ID) {
		t.Fatal("cleanup inherited or settled native request authority")
	}
	state := e.snapshot.(map[string]any)
	if _, exists := state["invocation"]; exists || state["custom"] != "kept" {
		t.Fatal("cleanup did not strip only reserved invocation metadata")
	}
	if _, exists := e.scheduled[start.ID]; exists {
		t.Fatal("cleanup retained its consumed reservation")
	}
	duplicate := invokeCleanupNotice(t, e, r, start, nil, nil)
	if duplicate.Err != nil || len(duplicate.Effects) != 0 || duplicate.Manifest != nil {
		t.Fatalf("duplicate cleanup executed again: %+v", duplicate)
	}
}

// TestCleanupDispatchRejectsOtherRolesWithoutConsuming keeps exact native claims separate from callback names.
func TestCleanupDispatchRejectsOtherRolesWithoutConsuming(t *testing.T) {
	for _, role := range []string{"callback", "event", "resource", "command", "invocation", "unknown"} {
		t.Run(role, func(t *testing.T) {
			e, r, _, start := cleanupFixture(t, `return function()
	error("wrong role entered cleanup")
end`)
			before := e.cloneScheduler()
			result := invokeCleanupNotice(t, e, r, start, nil, func(req *request) {
				switch role {
				case "callback":
					req.callback = start.ID
				case "event":
					req.event = "ready"
				case "resource":
					req.resource = &ResourceEvent{}
				case "command":
					req.command = &CommandCall{}
				case "invocation":
					req.invocation = &InvocationStart{ID: "forged"}
				case "unknown":
					req.cleanup += "a"
				}
			})
			if result.Err != nil || result.Invocation != "" || len(result.Effects) != 0 || !reflect.DeepEqual(e.cloneScheduler(), before) {
				t.Fatalf("incompatible role consumed cleanup: %+v", result)
			}
		})
	}
}

// TestCleanupDispatchRetiresUnavailableCreators skips Lua even when a previously delivered notice survives.
func TestCleanupDispatchRetiresUnavailableCreators(t *testing.T) {
	for _, unavailable := range []string{"manager closed", "creator retired"} {
		t.Run(unavailable, func(t *testing.T) {
			e, r, _, start := cleanupFixture(t, `return function()
	error("unavailable cleanup entered Lua")
end`)
			if unavailable == "manager closed" {
				e.invocations.close()
			} else {
				e.surfaces.RevokeOwner(e.scheduled[start.ID].owner)
			}
			result := invokeCleanupNotice(t, e, r, start, nil, nil)
			if result.Err != nil || result.Invocation != "" || len(result.Effects) != 0 || len(e.scheduled) != 0 {
				t.Fatalf("unavailable creator retained or ran cleanup: %+v", result)
			}
		})
	}
}
