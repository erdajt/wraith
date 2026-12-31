package ui

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/session"
)

// admissionNativeView opens a real copied native projection for focused command tests.
func admissionNativeView(t *testing.T, a *App, slot string) uint64 {
	t.Helper()
	a.syncNativeSurfaces()
	for _, buffer := range a.plugins.Surfaces().Index().Buffers {
		if buffer.Projection == slot {
			return surfaceWindowFixture(t, a, buffer.ID, true)
		}
	}
	t.Fatalf("native %s projection is missing", slot)
	return 0
}

// TestCommandCopiedReaderSnapshotMatchesCommittedState preserves focused identity through native projection changes.
func TestCommandCopiedReaderSnapshotMatchesCommittedState(t *testing.T) {
	for _, scenario := range []string{"prompt changed", "prompt cleared", "conversation changed", "visual unchanged", "insert truncated"} {
		t.Run(scenario, func(t *testing.T) {
			a := admissionFixture(t)
			a.Prompt.Set("draft 雪\nsecond line")
			a.Session.Messages = []session.Message{{Role: "assistant", Content: "first answer"}}
			slot := "prompt"
			if scenario == "conversation changed" {
				slot = "conversation"
			}
			id := admissionNativeView(t, a, slot)
			view := a.windows[id]
			original := view.surface.reader
			second := surfaceWindowFixture(t, a, view.surface.window.BufferID, false)
			other := a.windows[second].surface.reader
			original.Buffer.Pos, original.Buffer.Search, original.Offset = 3, "draft", 2
			a.syncSurfaceCursor(view.surface)
			switch scenario {
			case "prompt changed":
				a.Prompt.Set("new prefix\ndraft 雪\nsecond line")
			case "conversation changed":
				a.Session.Messages = append(a.Session.Messages, session.Message{Role: "user", Content: "next question"})
			case "visual unchanged":
				original.Buffer.Mode, original.Buffer.Anchor = "visual", 1
				original.Buffer.Count, original.Buffer.Pending = "12", "y"
			case "insert truncated":
				original.Buffer.Mode, original.Buffer.Pos = "insert", len(original.Buffer.Text)
				a.syncSurfaceCursor(view.surface)
				a.Prompt.Set(strings.Repeat("界", 24<<10))
			}
			a.commandMode, a.command = true, "probe"
			line, source := ":probe", commandInputColon
			if scenario == "prompt cleared" {
				a.commandMode, a.command = false, ""
				line, source = "/probe", commandInputPrompt
			}
			cmd := a.submitCommand(line, source)
			if cmd == nil {
				t.Fatalf("copied reader command was rejected: %s", a.notice)
			}
			if view.surface.reader != original || a.windows[second].surface.reader != other {
				t.Fatal("projection preview replaced a live reader identity")
			}
			if scenario == "visual unchanged" && (original.Buffer.Mode != "visual" || original.Buffer.Pending != "y" || original.Buffer.Count != "12") {
				t.Fatal("unchanged reader lost selection or pending input")
			}
			if scenario == "insert truncated" && original.Buffer.Mode != "normal" {
				t.Fatal("truncated projection retained an editable insert cursor")
			}
			if scenario == "prompt cleared" && (a.Prompt.String() != "" || original.Buffer.String() != "" || original.Buffer.Pos != 0 || other.Buffer.String() != "" || other.Buffer.Pos != 0) {
				t.Fatal("cleared prompt retained copied text or a nonzero cursor")
			}
			before := a.plugins.Surfaces().Index()
			a.syncSurfaceCursor(view.surface)
			if !reflect.DeepEqual(before, a.plugins.Surfaces().Index()) {
				t.Fatal("accepted projection needed a corrective cursor publication")
			}

			message := cmd().(pluginResultMsg)
			if message.Result.Err != nil || len(message.Result.Effects) != 2 {
				t.Fatalf("callback failed: %+v", message.Result)
			}
			var observed struct {
				Target   string
				Input    json.RawMessage
				Surfaces plugin.SurfaceIndex
			}
			if err := json.Unmarshal([]byte(message.Result.Effects[0].Argument), &observed); err != nil {
				t.Fatal(err)
			}
			actualInput, err := json.Marshal(a.inputSnapshot())
			if err != nil {
				t.Fatal(err)
			}
			// lua writes an empty list as an empty object
			observed.Input = bytes.Replace(observed.Input, []byte(`"selections":{}`), []byte(`"selections":[]`), 1)
			var got, want any
			if err := json.Unmarshal(observed.Input, &got); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(actualInput, &want); err != nil {
				t.Fatal(err)
			}
			if observed.Target != a.pluginInputTarget() || !reflect.DeepEqual(got, want) || !reflect.DeepEqual(observed.Surfaces, before) {
				t.Fatalf("callback did not capture the committed focused reader: input=%s actual=%s", observed.Input, actualInput)
			}
			a.Update(message)
			if a.Prompt.String() != "accepted callback" {
				t.Fatalf("focused command effects lost ownership: %s", a.notice)
			}
		})
	}
}

// TestCommandStaleNativeViewsRejectWithoutRepair leaves stale editor data for ordinary reconciliation.
func TestCommandStaleNativeViewsRejectWithoutRepair(t *testing.T) {
	for _, stale := range []string{"store text", "store window", "removed window", "cache missing", "cache revision", "reader text", "reader cursor"} {
		t.Run(stale, func(t *testing.T) {
			a := admissionFixture(t)
			a.Prompt.Set("original draft")
			id := admissionNativeView(t, a, "prompt")
			view := a.windows[id]
			window := view.surface.window
			store := a.plugins.Surfaces()
			var err error
			switch stale {
			case "store text":
				_, err = store.HostUpsert("prompt", []string{"external edit"}, false)
			case "store window":
				window.Cursor.Column = 1
				_, err = store.HostApply(plugin.SurfaceMutation{Operation: "window.configure", ID: window.ID, Expected: window.Revision, Window: &window})
			case "removed window":
				_, err = store.HostApply(plugin.SurfaceMutation{Operation: "window.delete", ID: window.ID, Expected: window.Revision})
			case "cache missing":
				delete(a.surfaceBuffers, window.BufferID)
			case "cache revision":
				buffer := a.surfaceBuffers[window.BufferID]
				buffer.Revision++
				a.surfaceBuffers[window.BufferID] = buffer
			case "reader text":
				view.surface.reader.Buffer.Set("unpublished reader text")
			case "reader cursor":
				view.surface.reader.Buffer.Pos = 1
			}
			if err != nil {
				t.Fatal(err)
			}
			a.commandMode, a.command = true, "probe"
			before, original := admissionState(t, a), a.Prompt
			if cmd := a.submitCommand(":probe", commandInputColon); cmd != nil || !strings.Contains(a.notice, "native view changed") {
				t.Fatalf("stale native view was admitted: %s", a.notice)
			}
			if a.Prompt != original || !bytes.Equal(before, admissionState(t, a)) {
				t.Fatal("failed admission repaired or worsened stale state")
			}
		})
	}
}
