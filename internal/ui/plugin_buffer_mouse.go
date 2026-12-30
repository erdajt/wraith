package ui

import (
	"strings"
	"unicode/utf8"

	"github.com/erdajt/wraith/internal/plugin"
	"github.com/rivo/uniseg"
)

// surfaceMouse places a view's rune cursor using the same grapheme cells as its renderer.
func (a *App) surfaceMouse(place windowPlace, x, y int) {
	view := a.windows[place.id].surface
	lines := strings.Split(view.reader.Buffer.String(), "\n")
	cursor, _ := surfaceEditorCursor(view.reader.Buffer)
	row := view.reader.Offset + y - place.y - 1
	if x <= place.x || x >= place.x+place.width-1 || y <= place.y || row < 0 || row >= len(lines) || y >= place.y+place.height-1 {
		return
	}
	start := surfaceCursorOffset(lines, cursor)
	lineStart := surfaceCursorOffset(lines, plugin.SurfacePosition{Line: row})
	column := x - place.x - 1
	if row == cursor.Line {
		at, _ := runeDisplayRange(lines[row], start-lineStart, start-lineStart)
		column += max(0, at-max(1, place.width-2)+1)
	}
	position, cells, last := 0, 0, 0
	clusters := uniseg.NewGraphemes(lines[row])
	for clusters.Next() {
		_, width := displayCluster(clusters.Str(), cells)
		if cells+width > column {
			break
		}
		last = position
		cells += width
		position += utf8.RuneCountInString(clusters.Str())
	}
	if view.reader.Buffer.Mode != "insert" && position == len([]rune(lines[row])) {
		position = last
	}
	view.reader.Buffer.Pos = lineStart + position
	a.syncSurfaceCursor(view)
}
