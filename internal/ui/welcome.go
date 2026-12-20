package ui

import (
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
	if columns := emblemColumns(width, height); columns > 0 {
		sequence, frame := a.welcomePose()
		rows = append(rows, emblemLines(sequence, frame, columns, -1, p)...)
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

func (a *App) welcomePose() (int, int) {
	if !a.Config.Animations {
		return emblemIdle, 0
	}
	if a.frame < openingFrames {
		return emblemOpening, a.frame
	}
	return emblemIdle, (a.frame - openingFrames) % idleFrames
}
