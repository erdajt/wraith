package ui

import (
	"cmp"
	"fmt"

	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/session"
)

func (c *conversation) responseIdentity() string {
	if c.Session.Parent == "" {
		return "WRAITH"
	}
	return (activitySource{subject: cmp.Or(c.label, c.Session.Label), fallback: "WRAITH"}).text(c)
}

// messageHeading names who wrote a message and its number, on one row.
func messageHeading(identity string, m session.Message, turn int, selected bool, width int, mark string, p palette) string {
	label, tint := "YOU", p.Accent
	if m.Role == "assistant" {
		label, tint = identity, p.Second
		if selected {
			tint = p.Accent
		}
	} else {
		mark = bold(tint, "◇")
		if selected {
			mark = bold(tint, "◆")
		}
	}

	number := fmt.Sprintf("  %02d", turn)
	room := width - ansi.StringWidth(mark) - 1
	if room < ansi.StringWidth(number)+1 {
		number = ""
	}
	if room < 1 {
		return ""
	}
	label = ansi.Truncate(label, room-ansi.StringWidth(number), "…")
	heading := mark + " " + bold(tint, label) + ink(p.Muted, number)

	meta := ""
	if m.Edited {
		meta += " · edited"
	}
	if m.Interrupted {
		meta += " · interrupted"
	}
	room = width - ansi.StringWidth(heading)
	return heading + ink(p.Muted, ansi.Truncate(meta, room, "…"))
}
