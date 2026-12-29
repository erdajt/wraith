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

// messageHeading stays one row so animation cannot move the text or its mouse targets.
func messageHeading(identity string, m session.Message, turn int, selected bool, width, shineFrame int, mark, phase string, p palette) string {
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
	heading += ink(p.Muted, ansi.Truncate(meta, room, "…"))
	room = width - ansi.StringWidth(heading)
	if phase != "" && room >= 6 {
		dots := ansi.TruncateLeft(phase, ansi.StringWidth(phase)-3, "")
		phase = ansi.Truncate(phase, room-3, dots)
		textWidth := ansi.StringWidth(phase) - 3
		text := shine(ansi.Cut(phase, 0, textWidth), shineFrame, p.Muted, p)
		heading += ink(p.Muted, " · "+text+ansi.Cut(phase, textWidth, textWidth+3))
	}
	return heading
}

// activeAnswer follows the trailing assistant group only when this work belongs to it.
func (c *conversation) activeAnswer(jobs commandActivity) int {
	if !c.workingStatus(jobs.here > 0) || c.compacting {
		return -1
	}
	owned := false
	switch {
	case c.policyCancel != nil:
		owned = c.proposal != nil && c.proposal.Continue
	case c.executing:
		owned = c.activeRun.AgentRequested && c.activeRun.Session == c.Session.ID && c.activeRun.Generation == c.generation
	case c.busy:
		owned = !c.streamStopped && c.partial.Role == "assistant" || c.partial.Role == "" && c.phase == judgePhase
	case c.made() != nil && c.made().result == nil:
		owned = c.made().owner == c && c.made().session == c.Session.ID && c.made().generation == c.generation
	default:
		owned = jobs.assistantWaited
	}
	if !owned {
		return -1
	}

	end := len(c.Session.Messages) - 1
	if c.busy && !c.executing && c.partial.Role != "" {
		end++
	}
	answer := -1
	for i := end; i >= 0; i-- {
		m := c.partial
		if i < len(c.Session.Messages) {
			m = c.Session.Messages[i]
		}
		if m.Notice() {
			continue
		}
		if m.Role != "assistant" {
			break
		}
		answer = i
	}
	return answer
}

func (a *App) responseDots() string {
	if !a.Config.Animations {
		return "..."
	}
	dots := []rune("...")
	step := max(0, a.frame-a.shown.workingSince) % 15
	dots[step/5] = []rune(".·˙·.")[step%5]
	return string(dots)
}
