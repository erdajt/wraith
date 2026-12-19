package ui

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
)

var wraithWordmark = []string{
	"█   █  █▀▀▄  ▄▀▀▄  ▀█▀  ▀▀█▀▀  █   █",
	"█ ▄ █  █▄▄▀  █▄▄█   █     █    █▄▄▄█",
	"█▀ ▀█  █  █  █  █  ▄█▄    █    █   █",
}

func (a *App) welcome(width, height int, p palette) []string {
	if width <= 0 || height <= 0 {
		return nil
	}
	var rows []string
	if columns := hoodColumns(width, height); columns > 0 {
		sequence, frame := hoodIdle, 0
		if a.Config.Animations {
			if a.frame < openingFrames {
				sequence, frame = hoodOpening, a.frame
			} else {
				frame = (a.frame - openingFrames) % idleFrames
			}
		}
		rows = append(rows, hoodLines(sequence, frame, columns, p)...)
		rows = append(rows, "")
	}
	if width >= 48 && height >= 18 {
		for _, line := range wraithWordmark {
			rows = append(rows, bold(p.Accent, line))
		}
	} else {
		rows = append(rows, ansi.Truncate(bold(p.Accent, "W R A I T H"), width, ""))
	}
	if len(rows)+2 <= height {
		hint := ink(p.Muted, "write a prompt") + tip(ink(p.Muted, " · "), "/model choose a model", p)
		rows = append(rows, "", ansi.Truncate(hint, max(1, width-4), ""))
	}
	return rows
}

// the first request owns the handoff. replies, cancellation and reduced motion take precedence.
func (a *App) hoodFade() (int, bool) {
	c := a.shown
	step := fadeFrames - (c.fadeUntil - a.frame)
	return step, a.Config.Animations && c.busy && !c.streamStopped && c.partial.Content == "" &&
		(c.phase == "connecting" || c.phase == "thinking") && step >= 0 && step < fadeFrames
}

func (a *App) drawHoodFade(rows []string, width, occupied, step int, p palette) bool {
	height := len(rows)
	columns := hoodColumns(width, height+1)
	if columns == 0 || occupied >= height {
		return false
	}
	art := hoodLines(hoodDissolve, step, columns, p)
	x, y := (width-columns)/2, (height+1-len(art)-4)/2
	if width >= 48 && height+1 >= 18 {
		y--
	}

	const travel = 8
	advance := max(0, step-(fadeFrames-1-travel))
	weight := advance * advance * (3*travel - 2*advance)
	total := travel * travel * travel
	eyeX, eyeY := columns*26/hoodWidth, len(art)*14/hoodHeight
	x += (3 - eyeX - x) * weight / total
	y += (height - eyeY - y) * weight / total

	if advance >= travel-1 {
		row := min(height-1, y+eyeY)
		if row >= occupied {
			rows[row] = base(p, strings.Repeat(" ", max(0, x+eyeX-1))+a.watchMark(p), width)
			return true
		}
		return false
	}
	painted := false
	for i, line := range art {
		if y+i < occupied || y+i >= height {
			continue
		}
		if x < 0 {
			line = ansi.Cut(line, -x, columns)
		}
		if strings.TrimSpace(ansi.Strip(line)) == "" {
			continue
		}
		painted = true
		rows[y+i] = base(p, strings.Repeat(" ", max(0, x))+line, width)
	}
	return painted
}
