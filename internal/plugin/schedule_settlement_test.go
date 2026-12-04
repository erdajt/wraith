package plugin

import (
	"context"
	"reflect"
	"testing"
)

// TestSettlementPruningPreservesLiveAndDetachedSchedules checks actor-owned state and its rollback snapshot.
func TestSettlementPruningPreservesLiveAndDetachedSchedules(t *testing.T) {
	e := moduleProviderFixture(t)
	e.L.SetContext(t.Context())
	if err := e.L.DoString(`wraith.providers.register("custom", {
	models = function() end,
	show = function() end,
	chat = function()
		wraith.schedule(function()
			wraith.notify("inherited")
		end)
		wraith.schedule(function()
			wraith.notify("detached")
		end, { detached = true })
	end,
})`); err != nil {
		t.Fatal(err)
	}
	r := &Runtime{
		ctx: t.Context(), manifest: cloneManifest(e.manifest), surfaces: e.surfaces, invocations: e.invocations,
		queue: make(chan request, 128), pending: map[string]request{}, waiting: map[*completion]struct{}{}, discarded: map[string]bool{},
	}
	var calls []*Invocation
	var ids []string
	for range 2 {
		call, start := beginTestInvocation(t, r, `null`)
		calls = append(calls, call)
		if _, err := r.SubmitInvocation(start, nil, e.manifest.Config); err != nil {
			t.Fatal(err)
		}
		result := e.invoke(t.Context(), <-r.queue)
		if result.Err != nil || len(result.Effects) != 2 {
			t.Fatalf("real managed schedule creation: %+v", result)
		}
		for _, effect := range result.Effects {
			ids = append(ids, effect.Argument)
		}
	}
	before := e.captureRegistry()
	e.rollback = &before
	keptDetached, keptLive := e.scheduled[ids[1]], e.scheduled[ids[2]]
	r.AbortInvocation(calls[0].ID, context.Canceled)
	r.DiscardScheduled([]string{ids[3]})
	r.discardScheduled(e)
	for _, state := range []schedulerState{e.schedulerState, e.rollback.schedulerState} {
		if len(state.scheduled) != 2 || !reflect.DeepEqual(state.scheduled[ids[1]], keptDetached) || !reflect.DeepEqual(state.scheduled[ids[2]], keptLive) {
			t.Fatal("maintenance changed live work or retained dead schedules")
		}
	}
	e.restoreRegistry(before)
	if len(e.scheduled) != 2 {
		t.Fatal("rollback resurrected canceled or discarded work")
	}
	for i, id := range []string{ids[1], ids[2]} {
		if _, err := r.Submit(id, "", nil, e.manifest.Config); err != nil {
			t.Fatal(err)
		}
		result := e.invoke(t.Context(), <-r.queue)
		want, invocation := "detached", ""
		if i == 1 {
			want, invocation = "inherited", calls[1].ID
		}
		if result.Err != nil || result.Invocation != invocation || len(result.Effects) != 1 || result.Effects[0].Argument != want {
			t.Fatalf("retained callback changed after maintenance: %+v", result)
		}
	}
}
