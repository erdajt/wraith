package ui

import (
	"errors"
	"slices"
	"strings"

	"github.com/erdajt/wraith/internal/plugin"
)

// prepareCommandProjections previews native mirrors on a detached app without touching live views.
func (a *App) prepareCommandProjections() ([]plugin.NativeProjection, error) {
	prompt, promptTruncated := nativeSurfaceLines(a.Prompt.String())
	conversation, conversationTruncated := a.conversationSurfaceLines()
	projections := []plugin.NativeProjection{
		{Slot: "prompt", Lines: prompt, Truncated: promptTruncated},
		{Slot: "conversation", Lines: conversation, Truncated: conversationTruncated},
	}
	store := a.plugins.Surfaces()
	index := store.Index()
	stale := errors.New("native view changed · refresh the view and retry")
	for i := range projections {
		projection := &projections[i]
		baseline := &plugin.NativeProjectionBaseline{Windows: map[string]uint64{}}
		projection.Baseline = baseline
		for _, info := range index.Buffers {
			if info.Projection != projection.Slot {
				continue
			}
			buffer, err := store.Buffer(info.ID)
			if err != nil || buffer.Revision != info.Revision {
				return nil, stale
			}
			cached, ok := a.surfaceBuffers[info.ID]
			if !ok || cached.Revision != info.Revision || cached.Editable != buffer.Editable || cached.Truncated != buffer.Truncated || !slices.Equal(cached.Lines, buffer.Lines) {
				return nil, stale
			}
			baseline.BufferID, baseline.Revision = info.ID, info.Revision
			text := strings.Join(buffer.Lines, "\n")
			for _, window := range index.Windows {
				if window.BufferID != info.ID {
					continue
				}
				baseline.Windows[window.ID] = window.Revision
				view := a.windows[a.surfaceWindows[window.ID]]
				if view == nil || view.surface == nil || view.surface.reader == nil || view.surface.reader.Buffer == nil {
					return nil, stale
				}
				local := view.surface
				b := local.reader.Buffer
				cursor, mode := surfaceEditorCursor(b)
				if local.revision != info.Revision || local.window.ID != window.ID || local.window.BufferID != info.ID ||
					local.window.Revision != window.Revision || local.window.Cursor != window.Cursor || local.window.Mode != window.Mode ||
					b.String() != text || b.Pos < 0 || b.Pos > len(b.Text) || cursor != window.Cursor || mode != window.Mode {
					return nil, stale
				}
			}
			break
		}
		for id, cached := range a.surfaceBuffers {
			if cached.Projection == projection.Slot && id != baseline.BufferID {
				return nil, stale
			}
		}
		for _, view := range a.windows {
			if view.surface != nil && view.surface.window.BufferID == baseline.BufferID && baseline.Windows[view.surface.window.ID] == 0 {
				return nil, stale
			}
		}
		if focused := a.focusedSurfaceView(); focused != nil && focused.window.BufferID == baseline.BufferID {
			view, surface, reader := *a.conversationView, *focused, *focused.reader
			buffer := *reader.Buffer
			syncSurfaceEditor(&buffer, strings.Join(projection.Lines, "\n"), projection.Slot == "prompt" && !projection.Truncated, false)
			reader.Buffer = &buffer
			surface.reader, view.surface = &reader, &surface
			a.conversationView = &view
		}
	}
	return projections, nil
}
