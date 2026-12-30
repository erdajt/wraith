package ui

import (
	"errors"
	"slices"

	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/vim"
)

type surfaceView struct {
	window   plugin.SurfaceWindow
	reader   *reader
	revision uint64
	from     origin
}

// origin is where the keys went before a window took them: its window, and the prompt or the text above it.
type origin struct {
	window uint64
	focus  string
}

// focusedSurfaceView returns the plugin editor attached to the current conversation leaf.
func (a *App) focusedSurfaceView() *surfaceView {
	if a.focus == "chat" && a.conversationView != nil {
		return a.conversationView.surface
	}
	return nil
}

// applySurfaceMutation takes in a change of a package, unless it has to wait for an earlier one.
func (a *App) applySurfaceMutation(runtime *plugin.Runtime, mutation plugin.SurfaceMutation) error {
	if runtime == nil || runtime != a.plugins {
		return errors.New("surface belongs to an inactive runtime")
	}
	if runtime.Surfaces().Hold(mutation) {
		return nil
	}
	return a.commitSurfaceMutation(runtime, mutation)
}

// applyDueSurfaces takes in the changes that waited for an earlier one, which came or was given up.
func (a *App) applyDueSurfaces() {
	surfaces := a.plugins.Surfaces()
	for next, due := surfaces.Due(); due; next, due = surfaces.Due() {
		if err := a.commitSurfaceMutation(a.plugins, next); err != nil {
			surfaces.Discard([]plugin.SurfaceMutation{next})
			a.notice = "lua surface: " + err.Error()
		}
	}
}

// commitSurfaceMutation validates host placement before committing a revisioned plugin edit.
func (a *App) commitSurfaceMutation(runtime *plugin.Runtime, mutation plugin.SurfaceMutation) error {
	if (mutation.Operation == "window.create" || mutation.Operation == "window.configure") && mutation.Window != nil {
		window := mutation.Window
		placement := mutation.Operation == "window.create"
		if !placement {
			current, err := runtime.Surfaces().Window(mutation.ID)
			if err != nil {
				return err
			}
			placement = current.Kind != window.Kind || current.Position != window.Position || current.RelativeTo != window.RelativeTo
		}
		if mutation.Operation == "window.create" && len(a.windows) >= 64 {
			return errors.New("workspace window limit reached")
		}
		if placement && window.RelativeTo != "" {
			relative := a.windows[a.surfaceWindows[window.RelativeTo]]
			if relative == nil || window.RelativeTo == mutation.ID || relative.surface.window.Kind == "float" {
				return errors.New("relative window must identify another live tiled window")
			}
		}
	}
	if (mutation.Operation == "window.focus" || mutation.Window != nil && mutation.Window.Focus) && (a.shown.inspection != nil || a.popup != nil || a.lent != nil || a.pluginDialog != nil || a.editing) {
		return errors.New("surface focus is unavailable while a dialog owns input")
	}
	delta, err := runtime.Surfaces().Apply(mutation)
	if err != nil {
		return err
	}
	a.applySurfaceDelta(delta, true)
	return nil
}

// applySurfaceDelta updates detached display caches after an accepted store mutation.
func (a *App) applySurfaceDelta(delta plugin.SurfaceDelta, external bool) {
	if a.surfaceBuffers == nil {
		a.surfaceBuffers = map[string]plugin.SurfaceBuffer{}
		a.surfaceRegions = map[string]plugin.SurfaceRegion{}
		a.surfaceWindows = map[string]uint64{}
	}
	a.surfaceRuntime = a.plugins
	for _, id := range delta.RemovedWindows {
		a.removeSurfaceWindow(id)
	}
	for _, id := range delta.RemovedBuffers {
		delete(a.surfaceBuffers, id)
		delete(a.surfaceKeymaps, id)
	}
	for _, id := range delta.RemovedRegions {
		delete(a.surfaceRegions, id)
	}
	if delta.Buffer != nil {
		a.cacheSurfaceBuffer(*delta.Buffer, external)
	}
	for _, buffer := range delta.ChangedBuffers {
		a.cacheSurfaceBuffer(buffer, external)
	}
	for _, window := range delta.ChangedWindows {
		if view := a.windows[a.surfaceWindows[window.ID]]; view != nil && view.surface != nil {
			view.surface.window = window
		}
	}
	if delta.Region != nil {
		a.surfaceRegions[delta.Region.ID] = *delta.Region
	}
	if delta.Window != nil {
		a.cacheSurfaceWindow(*delta.Window, delta.Operation == "window.focus")
	}
	if delta.Buffer != nil || len(delta.ChangedBuffers) > 0 {
		for _, view := range a.windows {
			if view.surface == nil {
				continue
			}
			id := view.surface.window.BufferID
			if delta.Buffer != nil && delta.Buffer.ID == id || slices.ContainsFunc(delta.ChangedBuffers, func(buffer plugin.SurfaceBuffer) bool { return buffer.ID == id }) {
				a.syncSurfaceCursor(view.surface)
			}
		}
	}
}

// cacheSurfaceBuffer synchronizes shared document text without borrowing another view's cursor.
func (a *App) cacheSurfaceBuffer(buffer plugin.SurfaceBuffer, external bool) {
	a.surfaceBuffers[buffer.ID] = buffer
	a.adoptNativeSurface(buffer)
	text := a.surfaceText(buffer)
	for _, view := range a.windows {
		if view.surface == nil || view.surface.window.BufferID != buffer.ID {
			continue
		}
		syncSurfaceEditor(view.surface.reader.Buffer, text, buffer.Editable, external)
		view.surface.reader.followed()
		view.surface.revision = buffer.Revision
	}
}

// syncSurfaceEditor applies native text and editability while preserving independent navigation.
func syncSurfaceEditor(b *vim.Buffer, text string, editable, external bool) {
	lostInsert := !editable && b.Mode == "insert"
	if lostInsert {
		b.Mode = "normal"
	}
	b.SyncText(text, external)
	if lostInsert && b.Pos == len(b.Text) && b.Pos > 0 && b.Text[b.Pos-1] != '\n' {
		b.Pos--
	}
}

// cacheSurfaceWindow attaches one store window to the native split tree or floating layer.
func (a *App) cacheSurfaceWindow(window plugin.SurfaceWindow, focus bool) {
	id := a.surfaceWindows[window.ID]
	view := a.windows[id]
	if view == nil {
		buffer, ok := a.surfaceBuffers[window.BufferID]
		if !ok {
			var err error
			buffer, err = a.plugins.Surfaces().Buffer(window.BufferID)
			if err != nil {
				return
			}
			a.surfaceBuffers[buffer.ID] = buffer
		}
		editor := newReader(a.surfaceText(buffer))
		for _, existing := range a.windows {
			if existing.surface != nil && existing.surface.window.BufferID == window.BufferID {
				editor.Buffer = existing.surface.reader.Buffer.NewView()
				break
			}
		}
		view = &conversationView{surface: &surfaceView{reader: editor, revision: buffer.Revision}, chatCursor: -1}
		a.nextWindowID++
		id = a.nextWindowID
		a.windows[id], a.surfaceWindows[window.ID] = view, id
		focus = focus || window.Focus
	}
	old := view.surface.window
	attached := old.ID == "" || old.BufferID != window.BufferID
	if old.ID == "" || old.Kind != window.Kind || old.Position != window.Position || old.RelativeTo != window.RelativeTo {
		a.detachSurfaceWindow(id)
		if window.Kind == "split" {
			if a.windowTree == nil {
				a.windowTree = &windowNode{id: id}
			} else {
				relative := a.windowID
				if window.RelativeTo != "" {
					relative = a.surfaceWindows[window.RelativeTo]
				}
				if !a.windowTree.contains(relative) {
					relative = a.windowTree.layout(windowRect{width: 100, height: 100}, a.windowID)[0].id
				}
				a.windowTree.split(relative, id, window.Position == "left" || window.Position == "right")
				if window.Position == "left" || window.Position == "above" {
					a.windowTree.swap(relative, id)
				}
			}
		}
		a.ensureSurfaceFallback()
	}
	if view.surface.window.BufferID != "" && view.surface.window.BufferID != window.BufferID {
		buffer, err := a.plugins.Surfaces().Buffer(window.BufferID)
		if err == nil {
			a.surfaceBuffers[buffer.ID] = buffer
			view.surface.reader = newReader(a.surfaceText(buffer))
			for _, existing := range a.windows {
				if existing != view && existing.surface != nil && existing.surface.window.BufferID == buffer.ID {
					view.surface.reader.Buffer = existing.surface.reader.Buffer.NewView()
					break
				}
			}
			view.surface.revision = buffer.Revision
		}
	}
	if attached || window.Cursor != old.Cursor {
		view.surface.reader.Buffer.Pos = surfaceCursorOffset(a.surfaceBuffers[window.BufferID].Lines, window.Cursor)
	}
	if attached || window.Follow != old.Follow {
		view.surface.reader.Follow = window.Follow
		view.surface.reader.followed()
	}
	if attached || window.Mode != old.Mode {
		b := view.surface.reader.Buffer
		b.Mode, b.Pending, b.Count, b.OperatorCount = window.Mode, "", "", ""
	}
	focus = focus || window.Focus
	window.Focus = false
	view.surface.window = window
	if window.Kind == "split" {
		rect := windowRect{width: a.conversationWidth(), height: a.bodyHeight()}
		placed := old.Kind != window.Kind
		if window.WidthRatio > 0 && (placed || old.WidthRatio != window.WidthRatio) {
			a.windowTree.setExtent(id, true, int(window.WidthRatio*float64(rect.width)), rect)
		} else if window.WidthRatio == 0 && (placed || old.Width != window.Width) {
			a.windowTree.setExtent(id, true, window.Width, rect)
		}
		if window.HeightRatio > 0 && (placed || old.HeightRatio != window.HeightRatio) {
			a.windowTree.setExtent(id, false, int(window.HeightRatio*float64(rect.height)), rect)
		} else if window.HeightRatio == 0 && (placed || old.HeightRatio != window.HeightRatio || old.Height != window.Height) {
			a.windowTree.setExtent(id, false, window.Height, rect)
		}
	}
	if focus {
		a.focusWindow(id)
	}
	if old.ID == "" && a.surfaceBuffers[window.BufferID].Terminal != nil {
		a.closePages(window.ID)
	}
}

// removeSurfaceWindow closes only the view and gives the keys back to where they were before it had them, or to a live
// conversation when that is gone.
func (a *App) removeSurfaceWindow(handle string) {
	id := a.surfaceWindows[handle]
	if id == 0 {
		return
	}
	shell, from := false, origin{}
	if view := a.windows[id]; view != nil && view.surface != nil {
		shell = a.surfaceBuffers[view.surface.window.BufferID].Terminal != nil
		from = view.surface.from
	}
	delete(a.surfaceWindows, handle)
	delete(a.windows, id)
	for _, view := range a.windows {
		if view.surface != nil && view.surface.from.window == id {
			view.surface.from = from
		}
	}
	a.detachSurfaceWindow(id)
	a.ensureSurfaceFallback()
	if a.windowID == id {
		focus, notice := a.focus, a.notice
		if a.windows[from.window] == nil {
			from.window = a.windowTree.layout(windowRect{width: 100, height: 100}, 0)[0].id
		}
		a.focusWindow(from.window)
		if focus == "prompt" || from.focus == "prompt" {
			a.focus = "prompt"
		}
		if shell {
			a.focus, a.notice = "prompt", notice
		}
	}
}

// detachSurfaceWindow removes a tiled placement before a close or layout migration.
func (a *App) detachSurfaceWindow(id uint64) {
	if a.windowTree == nil {
		return
	}
	if a.windowTree.id == id {
		a.windowTree = nil
	} else {
		a.windowTree.remove(id)
	}
}

// ensureSurfaceFallback keeps a native conversation available when owned tiled views disappear.
func (a *App) ensureSurfaceFallback() {
	if a.windowTree != nil {
		return
	}
	a.nextWindowID++
	a.windowTree = &windowNode{id: a.nextWindowID}
	a.windows[a.nextWindowID] = &conversationView{chatCursor: -1, selected: -1, follow: true}
}

// reconcileSurfaces drops revoked owners and refreshes changed snapshots outside rendering.
func (a *App) reconcileSurfaces() {
	paused := a.surfaceReplay
	a.surfaceReplay = true
	defer func() { a.surfaceReplay = paused }()
	if a.surfaceRuntime != a.plugins {
		a.castAdrift()
		for id := range a.surfaceWindows {
			a.removeSurfaceWindow(id)
		}
		a.surfaceBuffers, a.surfaceRegions, a.surfaceWindows = nil, nil, nil
		a.surfaceKeymaps = nil
		a.surfaceRuntime = a.plugins
	}
	if a.plugins == nil {
		return
	}
	index := a.plugins.Surfaces().Index()
	liveWindows, liveBuffers, liveRegions := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, buffer := range index.Buffers {
		liveBuffers[buffer.ID] = true
		if cached, ok := a.surfaceBuffers[buffer.ID]; !ok || cached.Revision != buffer.Revision {
			if value, err := a.plugins.Surfaces().Buffer(buffer.ID); err == nil {
				a.applySurfaceDelta(plugin.SurfaceDelta{Buffer: &value}, true)
			}
		}
	}
	for _, window := range index.Windows {
		liveWindows[window.ID] = true
		view := a.windows[a.surfaceWindows[window.ID]]
		if view == nil || view.surface.window.Revision != window.Revision {
			a.applySurfaceDelta(plugin.SurfaceDelta{Window: &window}, true)
		}
	}
	for _, region := range index.Regions {
		liveRegions[region.ID] = true
		if cached, ok := a.surfaceRegions[region.ID]; !ok || cached.Revision != region.Revision {
			if value, err := a.plugins.Surfaces().Region(region.ID); err == nil {
				a.applySurfaceDelta(plugin.SurfaceDelta{Region: &value}, true)
			}
		}
	}
	for id := range a.surfaceWindows {
		if !liveWindows[id] {
			a.removeSurfaceWindow(id)
		}
	}
	for id := range a.surfaceBuffers {
		if !liveBuffers[id] {
			delete(a.surfaceBuffers, id)
			delete(a.surfaceKeymaps, id)
		}
	}
	for id := range a.surfaceRegions {
		if !liveRegions[id] {
			delete(a.surfaceRegions, id)
		}
	}
}

// surfaceCursorOffset converts a validated line and rune column to the editor's rune offset.
func surfaceCursorOffset(lines []string, cursor plugin.SurfacePosition) int {
	position := 0
	for i, line := range lines {
		if i == cursor.Line {
			return position + min(max(0, cursor.Column), len([]rune(line)))
		}
		position += len([]rune(line)) + 1
	}
	return max(0, position-1)
}
