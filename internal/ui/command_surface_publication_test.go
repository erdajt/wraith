package ui

import (
	"reflect"
	"testing"

	"github.com/erdajt/wraith/internal/plugin"
)

// TestNativePublicationLeavesUnrelatedCursorLocal limits cursor writes to buffers in the accepted delta.
func TestNativePublicationLeavesUnrelatedCursorLocal(t *testing.T) {
	for _, changedList := range []bool{false, true} {
		name := "buffer"
		if changedList {
			name = "changed buffers"
		}
		t.Run(name, func(t *testing.T) {
			a := pluginFixture(t, "")
			a.Prompt.Set("draft")
			a.syncNativeSurfaces()
			buffer := surfaceFixture(t, a, true)
			id := surfaceWindowFixture(t, a, buffer.ID, true)
			view := a.windows[id].surface
			view.reader.Buffer.Pos, view.reader.Buffer.Mode = 4, "insert"
			before, err := a.plugins.Surfaces().Window(view.window.ID)
			if err != nil {
				t.Fatal(err)
			}

			delta, err := a.plugins.Surfaces().HostUpsert("prompt", []string{"changed draft"}, false)
			if err != nil {
				t.Fatal(err)
			}
			if changedList {
				delta.ChangedBuffers, delta.Buffer = []plugin.SurfaceBuffer{*delta.Buffer}, nil
			}
			a.applySurfaceDelta(delta, true)
			after, err := a.plugins.Surfaces().Window(view.window.ID)
			if err != nil || after != before || view.window != before {
				t.Fatalf("native publication wrote an unrelated window: before=%+v after=%+v error=%v", before, after, err)
			}
			if view.reader.Buffer.Pos != 4 || view.reader.Buffer.Mode != "insert" || a.Prompt.String() != "changed draft" {
				t.Fatal("publication lost local navigation or failed to apply its own buffer")
			}
		})
	}
}

// TestCommandSnapshotPreparationDoesNotPublishDraft separates snapshot reads from ordinary native synchronization.
func TestCommandSnapshotPreparationDoesNotPublishDraft(t *testing.T) {
	a := pluginFixture(t, "")
	a.Prompt.Set("old draft")
	a.syncNativeSurfaces()
	var prompt plugin.SurfaceBuffer
	for _, buffer := range a.surfaceBuffers {
		if buffer.Projection == "prompt" {
			prompt = buffer
		}
	}
	if prompt.ID == "" {
		t.Fatal("native prompt was not published")
	}
	id := surfaceWindowFixture(t, a, prompt.ID, true)
	view := a.windows[id].surface
	a.Prompt.Set("new draft 雪")
	before, target := a.plugins.Surfaces().Index(), a.pluginTarget()
	projection := *a.nativeProjection
	original := a.Prompt

	snapshot := a.pluginSnapshotState("raw argument", "", nil, target)
	if snapshot["prompt"] != "new draft 雪" || snapshot["target"] != a.pluginInputTarget() {
		t.Fatal("pure snapshot lost intended input or its target")
	}
	if !reflect.DeepEqual(before, a.plugins.Surfaces().Index()) || !reflect.DeepEqual(projection, *a.nativeProjection) {
		t.Fatal("snapshot preparation published native state")
	}
	stored, err := a.plugins.Surfaces().Buffer(prompt.ID)
	if err != nil || !reflect.DeepEqual(stored, prompt) || !reflect.DeepEqual(a.surfaceBuffers[prompt.ID], prompt) {
		t.Fatal("snapshot preparation changed native text or display caches")
	}
	if a.Prompt != original || a.Prompt.String() != "new draft 雪" || view.reader.Buffer.String() != "old draft" || a.pluginTarget() != target {
		t.Fatal("snapshot preparation changed the draft or copied view")
	}
}
