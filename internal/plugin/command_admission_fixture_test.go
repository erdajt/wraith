package plugin

import (
	"slices"
	"testing"
)

// preparedSurfaceSnapshot detaches comparison data from slices the store treats as immutable.
func preparedSurfaceSnapshot(store *SurfaceStore) *SurfaceStore {
	copy := store.snapshot()
	for _, buffer := range copy.buffers {
		buffer.Lines = slices.Clone(buffer.Lines)
		buffer.Spans = slices.Clone(buffer.Spans)
		buffer.Keymaps = slices.Clone(buffer.Keymaps)
		for i := range buffer.decorations {
			buffer.decorations[i].spans = slices.Clone(buffer.decorations[i].spans)
		}
	}
	for id, region := range copy.regions {
		region.Lines = slices.Clone(region.Lines)
		region.Spans = slices.Clone(region.Spans)
		copy.regions[id] = region
	}
	return copy
}

// preparedCommandFixture creates a real command and decorated native view for admission checks.
func preparedCommandFixture(t *testing.T) (*Runtime, CommandCall) {
	t.Helper()
	r := openTestRuntime(t, `
wraith.providers.register("custom", {
	models = function() end,
	show = function() end,
	chat = function() end,
})
wraith.commands.create("probe", function(ctx)
	if ctx.verify then
		assert(ctx.prompt == "")
		local found = 0
		for _, info in ipairs(ctx.surfaces.buffers) do
			if info.projection == "prompt" or info.projection == "conversation" then
				local buffer = wraith.buffers.get(info.id)
				assert(info.revision == buffer.revision)
				assert(info.line_count == #buffer.lines)
				assert(buffer.lines[1] == (info.projection == "prompt" and "" or "current conversation"))
				found = found + 1
			end
		end
		assert(found == 2)
	end
	wraith.notify(ctx.argument)
end)
wraith.commands.create("hold", function(ctx)
	if ctx.replace then
		wraith.commands.create("probe", function()
			wraith.notify("replacement")
		end, "replacement", { replace = true })
	else
		wraith.commands.create("temporary", function() end)
	end
end)
`)
	store := r.Surfaces()
	delta, err := store.HostUpsert("prompt", []string{"draft", "second"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.HostUpsert("conversation", []string{"old conversation"}, false); err != nil {
		t.Fatal(err)
	}
	lease := store.OwnerLease("config")
	_, err = store.Apply(SurfaceMutation{
		Operation: "buffer.set_spans", ID: delta.Buffer.ID, Owner: "config", Lease: lease,
		Expected: delta.Buffer.Revision,
		Spans:    []SurfaceSpan{{Start: SurfacePosition{}, End: SurfacePosition{Column: 3}, Style: SurfaceStyle{Bold: true}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	id, err := store.Reserve("config", "window")
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.Apply(SurfaceMutation{
		Operation: "window.create", ID: id, Owner: "config", Lease: lease,
		Window: &SurfaceWindow{BufferID: delta.Buffer.ID, Cursor: SurfacePosition{Line: 1, Column: 4}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Reserve("config", "buffer"); err != nil {
		t.Fatal(err)
	}
	bufferID, err := store.Reserve("config", "buffer")
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.Apply(SurfaceMutation{
		Operation: "buffer.create", ID: bufferID, Owner: "config", Lease: lease,
		Buffer: &SurfaceBuffer{Lines: []string{"unrelated plugin text"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	entry, ok := r.Manifest().LookupCommand("probe")
	if !ok {
		t.Fatal("probe registration is missing")
	}
	return r, CommandCall{Binding: entry.Binding, Argument: "executed", TypedName: "probe", Origin: "slash", SourceOrigin: "slash"}
}

// holdCommandAdmission pauses the actor at a real unpublished registry revision.
func holdCommandAdmission(t *testing.T, r *Runtime, replace bool) Result {
	t.Helper()
	m := r.Manifest()
	entry, ok := m.LookupCommand("hold")
	if !ok {
		t.Fatal("hold registration is missing")
	}
	pending, err := r.Submit(entry.Binding.Callback, "", map[string]any{"replace": replace}, m.Config)
	if err != nil {
		t.Fatal(err)
	}
	result := receiveResult(t, pending)
	if result.Err != nil || result.Manifest == nil {
		t.Fatalf("registry publication did not hold the actor: %+v", result)
	}
	return result
}
