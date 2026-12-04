package plugin

import (
	"context"
	"testing"
)

// TestDetachedScheduleResourcesFollowTheirOwner keeps shared workers outside the parent request.
func TestDetachedScheduleResourcesFollowTheirOwner(t *testing.T) {
	r := openTestRuntime(t, `package.preload.worker = function()
	return {
		setup = function()
			wraith.providers.register("custom", {
				models = function() end,
				show = function() end,
				chat = function()
					wraith.schedule(function()
						wraith.timer.start(60000, function()
							error("unexpected timer")
						end)
					end)
					wraith.schedule(function(ctx)
						assert(ctx.invocation == nil)
						wraith.timer.start(60000, function()
							error("unexpected timer")
						end)
					end, { detached = true })
				end,
			})
		end,
	}
end
wraith.plugins.load("worker")
wraith.commands.create("remove", function()
	wraith.plugins.unload("worker")
end)`)
	parent, start := beginTestInvocation(t, r, `null`)
	pending, err := r.SubmitInvocation(start, nil, r.Manifest().Config)
	if err != nil {
		t.Fatal(err)
	}
	birth := receiveResult(t, pending)
	if birth.Err != nil || len(birth.Effects) != 2 {
		t.Fatalf("worker producer: %+v", birth)
	}
	var ids []string
	for _, effect := range birth.Effects {
		pending, err = r.Submit(effect.Argument, "", map[string]any{}, r.Manifest().Config)
		if err != nil {
			t.Fatal(err)
		}
		result := receiveResult(t, pending)
		if result.Err != nil || len(result.Effects) != 1 || result.Effects[0].Name != "resource.activate" {
			t.Fatalf("worker reservation: %+v", result)
		}
		ids = append(ids, result.Effects[0].Argument)
		if err := r.Activate(ids[len(ids)-1:]); err != nil {
			t.Fatal(err)
		}
	}
	r.AbortInvocation(parent.ID, context.Canceled)
	if _, err := r.services.Status(ids[0], start.Binding.Owner); err == nil {
		t.Fatal("parent cancellation retained inherited worker")
	}
	if _, err := r.services.Status(ids[1], start.Binding.Owner); err != nil {
		t.Fatalf("parent cancellation removed detached worker: %v", err)
	}

	for _, accept := range []bool{false, true} {
		result := submitManagerCommand(t, r, "remove", "")
		if result.Err != nil || result.Manifest == nil {
			t.Fatalf("owner unload: %+v", result)
		}
		if err := r.Acknowledge(result.Revision, accept); err != nil {
			t.Fatal(err)
		}
		_, err := r.services.Status(ids[1], start.Binding.Owner)
		if (err != nil) != accept {
			t.Fatalf("unload acceptance %v did not control worker lifetime: %v", accept, err)
		}
	}
}
