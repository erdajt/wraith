package ui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// changeFrame draws the change to a file the assistant waits to make: where, how much, as many lines of the diff
// as the screen has room for, and what the user can do about it.
func (a *App) changeFrame() []string {
	p, m, c := a.Config.Palette(), a.popup, a.offered()
	w, h := min(a.width-6, 110), min(a.height-2, 40)
	inner := w - 4
	heading := "◆ FILE CHANGE"
	if a.label != "" {
		heading += " · " + clean(a.label)
	} else if a.conversation == a.home {
		heading += " · your conversation"
	}
	what := "changes"
	if !c.before.State.Exists {
		what = "creates"
	}
	content := []string{
		bold(p.Warn, ansi.Truncate(heading, inner, "…")),
		ink(p.FG, ansi.Truncate(fmt.Sprintf("not written · %s %s · +%d −%d", what, clean(a.pathShown(c.target)), c.added, c.removed), inner, "…")),
	}
	if c.concern != "" {
		content = append(content, ink(p.Warn, ansi.Truncate("auto mode asks you: "+c.concern, inner, "…")))
	}
	content = append(content, "")

	slots := max(1, min(len(m.Items), 6))
	lines := strings.Split(c.unified, "\n")
	if c.unified == "" {
		lines = []string{"an empty file"}
	}
	room := max(1, h-2-len(content)-slots-2)
	for _, line := range lines[:min(len(lines), room)] {
		content = append(content, diffLine(p, ansi.Truncate(clean(strings.ReplaceAll(line, "\t", "    ")), inner, "…")))
	}
	divider := strings.Repeat("─", inner)
	if len(lines) > room {
		divider = fmt.Sprintf("… %d more lines · view full diff", len(lines)-room)
	}
	content = append(content, ink(p.Border, ansi.Truncate(divider, inner, "…")))

	for i, action := range m.Items[:slots] {
		content = append(content, choiceRow(action, i == m.Index, inner, p))
	}
	if hint := keyHints("j/k or ↑/↓ · enter selects · esc rejects", p); hint != "" {
		content = append(content, ansi.Truncate(hint, inner, "…"))
	}

	for i := range content {
		content[i] = " " + fit(content[i], inner) + " "
	}
	p.Border = p.Accent
	return frame(content, w, p, false, "", "")
}

// choiceRow draws one thing the user can answer, with its detail where there is room.
func choiceRow(choice item, chosen bool, width int, p palette) string {
	label := choice.Label
	if width >= 64 && choice.Detail != "" {
		label += " · " + choice.Detail
	}
	label = ansi.Truncate(clean(label), width-2, "…")
	if chosen {
		return "\x1b[1;7;" + color(p.Accent, false) + "m" + fit("› "+label, width) + reset
	}
	return ink(p.FG, "  "+label)
}
