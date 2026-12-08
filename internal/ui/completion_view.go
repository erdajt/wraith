package ui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// completionFrame renders the few commands around the current selection as a strip above the command line.
func (a *App) completionFrame() []string {
	choices, index, visible := a.completions()
	if !visible {
		return nil
	}
	_, prefix, _ := a.commandDraft()
	p := a.Config.Palette()
	w := min(a.mainWidth()-4, 72)
	if len(choices) == 0 {
		return []string{base(p, ink(p.Muted, "  no matching commands"), w)}
	}

	count := max(1, min(5, a.bodyHeight()-4))
	start := max(0, min(index-count/2, len(choices)-count))
	shown := choices[start:min(len(choices), start+count)]
	names := 0
	for _, choice := range shown {
		names = max(names, ansi.StringWidth(prefix+choice.Name))
	}
	rows := make([]string, len(shown))
	for i, choice := range shown {
		name := prefix + choice.Name
		detail := strings.Repeat(" ", names-ansi.StringWidth(name)+2) + ansi.Truncate(choice.Description, max(0, w-names-12), "…")
		if start+i != index {
			rows[i] = base(p, ink(p.FG, "  "+name)+ink(p.Muted, detail), w)
			continue
		}
		if len(choices) > len(shown) {
			detail += fmt.Sprintf("  %d/%d", index+1, len(choices))
		}
		rows[i] = base(p, bold(p.Accent, "› "+name)+ink(p.Muted, detail), w)
	}
	return rows
}
