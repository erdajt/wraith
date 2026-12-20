package ui

import (
	"cmp"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// drawConversations renders each leaf with its own viewport, search and selection.
// a window that floats over the whole screen is left out: it is drawn once the prompt and the rows under it are.
func (a *App) drawConversations(rows []string, p palette) {
	places := a.windowPlaces()
	bodyTop := a.geometry().body.y
	a.settleViews(places)
	for _, place := range places {
		view := a.windows[place.id]
		focused := place.id == a.windowID && a.focus == "chat"
		if a.overScreen(place.id) {
			continue
		}
		if view.surface != nil {
			a.overlay(rows, a.surfaceFrame(view.surface, place.width, place.height, p, focused), place.x, place.y)
			continue
		}

		lines := a.windowTranscript(view, max(10, place.width-5), focused)
		start := view.viewportStart(place.height)
		a.recordMouseRows(place, lines, start)
		ranges := a.mouseSelectionRanges(place, lines[min(start, len(lines)):min(start+place.height, len(lines))])
		if focused && view.follow && view.chatCursor >= 0 && view.chatCursor < start {
			view.chatCursor, view.chatColumn = start, 0
		}

		frame := make([]string, place.height)
		for y := range frame {
			content := ""
			rowPalette := p
			if start+y < len(lines) {
				line := lines[start+y]
				if a.Config.Appearance.UserHighlight && line.Message >= 0 && line.Message < len(a.Session.Messages) && (line.Section == "body" || strings.HasPrefix(line.Section, "body:")) {
					message := a.Session.Messages[line.Message]
					if message.Role == "user" && !message.Notice() {
						rowPalette.BG = p.UserBG
					}
				}

				query := view.search
				if focused && a.searchMode {
					query = a.command
				}
				content = highlightMatches(lines[start+y].Text, query, p)
				content = view.selectionLine(content, start+y, p, lines)
				for _, span := range ranges {
					if span.row == y {
						content = selectionRange(content, span.left, span.right, p)
					}
				}
				if focused && start+y == view.chatCursor {
					content = cursorText(content, view.chatColumn, p)
				}
			}
			frame[y] = base(rowPalette, "  "+content, place.width)
		}

		if len(a.Session.Messages) == 0 && !a.busy {
			welcome := a.welcome(place.width, place.height, p)
			if region, ok := a.surfaceRegion("welcome"); ok {
				width := place.width
				if region.Width > 0 {
					width = min(width, region.Width)
				}
				welcome = regionLines(region, width, min(place.height, len(region.Lines)), p)
			}
			y := max(0, (place.height-len(welcome))/2)
			for _, line := range welcome {
				if y >= len(frame) {
					break
				}
				pad := max(0, (place.width-ansi.StringWidth(line))/2)
				frame[y] = base(p, strings.Repeat(" ", pad)+line, place.width)
				y++
			}
		}

		a.overlay(rows, frame, place.x, place.y)
		if label, x, y := a.unseenMark(place); label != "" {
			a.overlay(rows, []string{"\x1b[0;" + color(cmp.Or(p.Ink, "#000000"), false) + ";" + color(p.Accent, true) + ";1m" + label + reset}, x, y)
		}

		border := p.Border
		if focused {
			border = p.Accent
		}
		if place.x > 0 {
			for y := place.y; y < place.y+place.height; y++ {
				a.overlay(rows, []string{ink(border, "│")}, place.x-1, y)
			}
		}
		if place.y > bodyTop {
			a.overlay(rows, []string{ink(border, strings.Repeat("─", place.width))}, place.x, place.y-1)
		}
	}
}

// drawScreenFloats draws the windows that float over the whole screen, above the prompt and what is under it.
func (a *App) drawScreenFloats(rows []string, p palette) {
	for _, place := range a.windowPlaces() {
		if a.overScreen(place.id) {
			focused := place.id == a.windowID && a.focus == "chat"
			a.overlay(rows, a.surfaceFrame(a.windows[place.id].surface, place.width, place.height, p, focused), place.x, place.y)
		}
	}
}
