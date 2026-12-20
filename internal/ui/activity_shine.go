package ui

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/rivo/uniseg"
)

func (a *App) shineFrame(active bool) int {
	if !active || !a.Config.Animations || !a.Config.Appearance.ActivityShine {
		return -1
	}
	return max(0, a.frame-a.shown.workingSince)
}

// shine changes only foreground over already clipped plain graphemes.
func shine(text string, frame int, base string, p palette) string {
	if frame < 0 || text == "" {
		return text
	}

	center := frame%(ansi.StringWidth(text)+6) - 3
	var out strings.Builder
	out.WriteString("\x1b[" + color(base, false) + "m")
	last, cell := base, 0
	clusters := uniseg.NewGraphemes(text)
	for clusters.Next() {
		width := clusters.Width()
		if width > 0 {
			tint := base
			distance := max(0, cell-center, center-(cell+width-1))
			if distance == 0 {
				tint = p.FG
			} else if distance <= 2 {
				tint = p.Accent
			}
			if tint != last {
				out.WriteString("\x1b[" + color(tint, false) + "m")
				last = tint
			}
		}
		out.WriteString(clusters.Str())
		cell += width
	}

	if last != base {
		out.WriteString("\x1b[" + color(base, false) + "m")
	}
	return out.String()
}
