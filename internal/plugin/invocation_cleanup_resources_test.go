package plugin

import "testing"

// TestCleanupResourcesFollowCreatorLifetime keeps actual managed workers independent from the ended original request.
func TestCleanupResourcesFollowCreatorLifetime(t *testing.T) {
	e, r, original, start := cleanupFixture(t, `return function()
	wraith.timer.start(60000, function()
		error("unexpected timer callback")
	end)
end`)
	creator := e.scheduled[start.ID].owner
	result := invokeCleanupNotice(t, e, r, start, nil, nil)
	if result.Err != nil || len(result.Effects) != 1 || result.Effects[0].Name != "resource.activate" || result.Effects[0].Invocation != "" {
		t.Fatalf("cleanup could not reserve its owned resource: %+v", result)
	}
	id := result.Effects[0].Argument
	if e.resources[id].invocation != "" || e.resources[id].owner != creator {
		t.Fatal("cleanup resource inherited the original request instead of its creator")
	}
	if err := r.Activate([]string{id}); err != nil {
		t.Fatal(err)
	}
	original.Close()
	if _, err := r.services.Status(id, creator); err != nil {
		t.Fatalf("original request release canceled cleanup resource: %v", err)
	}

	e.L.SetContext(t.Context())
	e.owner = "config"
	callback := e.callback(e.L, deferredFunction(t, e, `return function()
	wraith.plugins.unload("creator")
end`))
	result = invokeDeferredRequest(t, e, r, callback, "", nil)
	if result.Err != nil || result.Manifest == nil {
		t.Fatalf("creator retirement did not stage: %+v", result)
	}
	publishDeferredResult(t, e, r, true, nil)
	if _, err := r.services.Status(id, creator); err == nil {
		t.Fatal("accepted creator retirement retained cleanup resource")
	}
}
