package ui

import (
	"bytes"
	"encoding/json"
	"math"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/plugin"
)

// admissionState detaches editor, mirror and navigation data before a refused submission.
func admissionState(t *testing.T, a *App) []byte {
	t.Helper()
	index := a.plugins.Surfaces().Index()
	buffers := make(map[string]plugin.SurfaceBuffer)
	views := make(map[uint64]any)
	for _, info := range index.Buffers {
		buffer, err := a.plugins.Surfaces().Buffer(info.ID)
		if err != nil {
			t.Fatal(err)
		}
		buffers[info.ID] = buffer
	}
	for id, view := range a.windows {
		if view.surface != nil {
			views[id] = []any{view.surface.window, view.surface.revision, view.surface.reader}
		}
	}
	state := []any{a.Prompt, a.command, a.commandMode, a.completionQuery, a.completionIndex,
		a.inputIndex, a.inputDraft, a.inputDraftPosition, a.inputHistory, a.keyPending,
		index, buffers, a.surfaceBuffers, views}
	if a.nativeProjection != nil {
		state = append(state, []any{a.nativeProjection.session, a.nativeProjection.prompt,
			a.nativeProjection.partial, a.nativeProjection.messages, a.nativeProjection.ready})
	}
	encoded, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	return encoded
}

// TestCommandQueueRefusalKeepsEditorsAndMirrors tests real event admission while the runtime waits for publication.
func TestCommandQueueRefusalKeepsEditorsAndMirrors(t *testing.T) {
	for _, route := range []string{"enter", "submit", "colon"} {
		t.Run(route, func(t *testing.T) {
			a := admissionFixture(t)
			a.Prompt.Set("earlier draft")
			a.Prompt.Set("current draft")
			admissionInput(a, route, "probe")
			a.syncNativeSurfaces()
			var prompt string
			for _, info := range a.plugins.Surfaces().Index().Buffers {
				if info.Projection == "prompt" {
					prompt = info.ID
				}
			}
			buffer := a.surfaceBuffers[prompt]
			delta, err := a.plugins.Surfaces().HostApply(plugin.SurfaceMutation{
				Operation: "buffer.set_spans", ID: prompt, Expected: buffer.Revision,
				Spans: []plugin.SurfaceSpan{{End: plugin.SurfacePosition{Column: 1}, Style: plugin.SurfaceStyle{Bold: true}}},
			})
			if err != nil {
				t.Fatal(err)
			}
			a.applySurfaceDelta(delta, true)
			first := surfaceWindowFixture(t, a, prompt, false)
			second := surfaceWindowFixture(t, a, prompt, false)
			reader := a.windows[first].surface.reader
			mirrorText := reader.Buffer.String()
			reader.Buffer.Set("copied reader undo entry")
			reader.Buffer.Set(mirrorText)
			reader.Buffer.Mode, reader.Buffer.Pos = "normal", 0
			a.syncSurfaceCursor(a.windows[first].surface)
			reader.Buffer.Search, reader.Offset = "draft", 2
			a.windows[second].surface.reader.Buffer.Count = "12"
			release := fillAdmissionQueue(t, a)
			a.inputIndex, a.inputDraft, a.inputDraftPosition = 2, "recalled draft", 4
			a.completionQuery, a.completionIndex = "probe", 1
			a.Prompt.Register, a.Prompt.Search = []rune("yanked 雪"), "draft"
			before, original := admissionState(t, a), a.Prompt
			entry := tea.KeyMsg{Type: tea.KeyEnter}
			if route == "submit" {
				entry.Type = tea.KeyCtrlS
			}
			a.Update(entry)
			if !strings.Contains(a.notice, "queue") || a.Prompt != original || reader != a.windows[first].surface.reader || !bytes.Equal(before, admissionState(t, a)) {
				t.Fatalf("queue refusal changed aligned editors or mirrors: %s", a.notice)
			}
			history, err := a.Store.Inputs(a.Directory)
			if err != nil || len(history) != 0 {
				t.Fatalf("refused input reached disk: %v", err)
			}
			text := original.String()
			original.Key("esc", "")
			original.Key("u", "u")
			if original.String() == text {
				t.Fatal("refused submission erased undo history")
			}
			original.Key("ctrl+r", "")
			if original.String() != text {
				t.Fatal("refused submission erased redo history")
			}
			reader.Buffer.Key("u", "u")
			if reader.Buffer.String() != "copied reader undo entry" {
				t.Fatal("refused submission erased copied reader undo history")
			}
			reader.Buffer.Key("ctrl+r", "")
			if reader.Buffer.String() != mirrorText {
				t.Fatal("refused submission erased copied reader redo history")
			}
			a.syncSurfaceCursor(a.windows[first].surface)
			release()
			if cmd := a.runCommand("probe"); cmd == nil {
				t.Fatalf("queue did not recover: %s", a.notice)
			}
		})
	}
}

// TestCommandEncodingRefusalRetainsDirtyDraft never publishes the prospective empty prompt on encoding errors.
func TestCommandEncodingRefusalRetainsDirtyDraft(t *testing.T) {
	for _, failure := range []string{"config", "snapshot"} {
		t.Run(failure, func(t *testing.T) {
			a := admissionFixture(t)
			a.Prompt.Set("published draft")
			a.syncNativeSurfaces()
			a.Prompt.Set("/probe")
			if failure == "config" {
				a.Config.Temperature = math.NaN()
			} else {
				a.Directory = strings.Repeat("x", 1<<20)
			}
			before, original := admissionState(t, a), a.Prompt
			if cmd := a.submitCommand(a.Prompt.String(), commandInputPrompt); cmd != nil || !strings.HasPrefix(a.notice, "lua:") {
				t.Fatalf("invalid callback data was admitted: %s", a.notice)
			}
			if a.Prompt != original || !bytes.Equal(before, admissionState(t, a)) {
				t.Fatal("encoding refusal published dirty or empty prospective input")
			}
		})
	}
}

// TestAdmittedCallbackFailureKeepsNewerDraft treats callback errors as asynchronous outcomes.
func TestAdmittedCallbackFailureKeepsNewerDraft(t *testing.T) {
	a := admissionFixture(t)
	cmd := admissionInput(a, "submit", "probe fail")()
	if cmd == nil || a.Prompt.String() != "" {
		t.Fatalf("valid command was not admitted: %s", a.notice)
	}
	a.Prompt.Set("newer user draft")
	a.Update(cmd())
	if a.Prompt.String() != "newer user draft" || len(a.inputHistory) != 1 {
		t.Fatal("callback failure restored its consumed input over a newer draft")
	}
}
