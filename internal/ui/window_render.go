package ui

import (
	"cmp"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// drawConversations renders each leaf with its own viewport, search and selection.
// a window that floats over the whole screen is left out: it is drawn once the prompt and the rows under it are.
func (a *App) drawConversations(rows []string, p palette) bool {
	fading := false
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
		if focused && view.follow && view.chatCursor >= 0 && view.chatCursor < start {
			view.chatCursor, view.chatColumn = start, 0
		}

		frame := make([]string, place.height)
		var art, painted []string
		m := a.handoff
		if a.showHandoff() && m.step < blinkAt && place.id == m.window {
			if place.width >= m.x+m.columns && place.height >= m.y+m.columns*hoodHeight/hoodWidth/2 {
				art = hoodLines(m.sequence, m.pose, m.columns, m.step, p)
				painted = make([]string, len(art))
			} else {
				a.handoff = nil
			}
		}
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
				if focused && start+y == view.chatCursor {
					content = cursorText(content, view.chatColumn, p)
				}
			}
			content = "  " + content
			frame[y] = base(rowPalette, content, place.width)
			if art != nil && y >= m.y && y-m.y < len(art) {
				line, fits := m.paintRow(art[y-m.y], content, place.width, rowPalette)
				if !fits {
					a.handoff, art, painted = nil, nil, nil
					continue
				}
				painted[y-m.y] = line
			}
		}

		if painted != nil {
			fading = true
		}
		for i, line := range painted {
			if line != "" {
				frame[m.y+i] = line
			}
		}

		if len(a.Session.Messages) == 0 && !a.busy {
			welcome := a.welcome(place.width, place.height, p)
			region, custom := a.surfaceRegion("welcome")
			if custom {
				width := place.width
				if region.Width > 0 {
					width = min(width, region.Width)
				}
				welcome = regionLines(region, width, min(place.height, len(region.Lines)), p)
			}
			y := max(0, (place.height-len(welcome))/2)
			if columns := hoodColumns(place.width, place.height); !custom && columns > 0 && place.id == a.windowID {
				sequence, pose := a.welcomePose()
				a.lastHood = hoodOrigin{owner: a.shown, window: place.id, x: (place.width - columns) / 2, y: y, columns: columns, sequence: sequence, pose: pose}
			}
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
	return fading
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
