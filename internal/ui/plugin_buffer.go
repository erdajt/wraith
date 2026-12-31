package ui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/vim"
)

// pluginBufferKey applies native Vim input to one view and publishes shared text by revision.
func (a *App) pluginBufferKey(k tea.KeyMsg) tea.Cmd {
	view := a.focusedSurfaceView()
	if view == nil {
		return nil
	}
	buffer, ok := a.surfaceBuffers[view.window.BufferID]
	if !ok {
		a.reconcileSurfaces()
		return nil
	}
	b := view.reader.Buffer
	key := k.String()
	if !buffer.Editable {
		text, _ := view.reader.key(k, max(1, a.chatHeight()-2))
		a.syncSurfaceCursor(view)
		if text != "" {
			return a.copyYanked(b)
		}
		return nil
	}
	if b.Mode != "insert" && b.Mode != "search" && turnsPage(key) {
		view.reader.Follow = false
		key = pageStep(b, key, max(1, a.chatHeight()-2))
	}
	text := ""
	if k.Type == tea.KeyRunes || k.Type == tea.KeySpace {
		text = string(k.Runes)
	}
	return a.editBuffer(view, buffer, key, text)
}

// editBuffer applies one key to a buffer that can be changed and publishes the text it leaves.
func (a *App) editBuffer(view *surfaceView, buffer plugin.SurfaceBuffer, key, text string) tea.Cmd {
	b := view.reader.Buffer
	before := b.String()
	a.macros.Key(b, key, text)
	if b.Notice != "" {
		a.notice = b.Notice
	}
	if b.String() != before {
		mutation := plugin.SurfaceMutation{Operation: "buffer.set_lines", ID: buffer.ID, Owner: buffer.Owner, Expected: buffer.Revision, Start: 0, End: len(buffer.Lines), Lines: strings.Split(b.String(), "\n")}
		delta, err := a.plugins.Surfaces().HostApply(mutation)
		if err != nil {
			if current, readErr := a.plugins.Surfaces().Buffer(buffer.ID); readErr == nil {
				a.cacheSurfaceBuffer(current, true)
			} else {
				a.reconcileSurfaces()
			}
			a.notice = "buffer edit failed: " + err.Error()
			return nil
		}
		a.applySurfaceDelta(delta, false)
	}
	a.syncSurfaceCursor(view)
	if b.Yanked && len(b.Register) > 0 {
		return a.copyYanked(b)
	}
	return nil
}

// syncSurfaceCursor publishes rune coordinates without altering another view's navigation. a cursor in the output of a
// job is the workspace's own: its package does not hold that text.
func (a *App) syncSurfaceCursor(view *surfaceView) {
	if a.surfaceReplay {
		return
	}
	window := view.window
	window.Follow = view.reader.Follow
	if a.surfaceBuffers[window.BufferID].Job == "" {
		window.Cursor, window.Mode = surfaceEditorCursor(view.reader.Buffer)
	}
	if window == view.window {
		return
	}
	delta, err := a.plugins.Surfaces().HostApply(plugin.SurfaceMutation{Operation: "window.configure", ID: window.ID, Owner: window.Owner, Expected: window.Revision, Window: &window})
	if err == nil && delta.Window != nil {
		view.window = *delta.Window
	} else if err != nil {
		a.notice = "buffer cursor: " + err.Error()
	}
}

// surfaceEditorCursor converts local navigation to the store's normal or insert coordinates.
func surfaceEditorCursor(buffer *vim.Buffer) (plugin.SurfacePosition, string) {
	position := plugin.SurfacePosition{}
	for _, ch := range buffer.Text[:max(0, min(buffer.Pos, len(buffer.Text)))] {
		if ch == '\n' {
			position.Line++
			position.Column = 0
		} else {
			position.Column++
		}
	}
	mode := "normal"
	if buffer.Mode == "insert" {
		mode = "insert"
	}
	return position, mode
}
