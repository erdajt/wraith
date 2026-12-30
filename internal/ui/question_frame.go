package ui

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/rivo/uniseg"
)

// paper is what the rows of a body depend on besides its text.
type paper struct {
	width  int
	colors palette
}

// questionFrame draws what a package asks: its title, as much of what the choice is about as the screen has room for,
// and the choices, which stay in view.
func (a *App) questionFrame() []string {
	p, m, d := a.Config.Palette(), a.popup, a.asking()
	w, h := min(a.width-6, 110), min(a.height-2, 40)
	inner := w - 4
	content := []string{bold(p.Warn, ansi.Truncate(clean(m.Title), inner, "…")), ""}

	slots := max(1, min(len(m.Items), 6))
	if len(d.spec.Body.Lines) > 0 {
		if here := (paper{inner, p}); d.paper != here {
			d.rows, d.paper = bodyRows(a.withValues(d.spec), inner, p), here
		}
		room := max(1, h-2-len(content)-slots-2)
		content = append(content, d.rows[:min(len(d.rows), room)]...)
		divider := strings.Repeat("─", inner)
		if more := len(d.rows) - room; more > 0 {
			divider = fmt.Sprintf("… %d more lines", more)
		}
		content = append(content, ink(p.Border, divider))
	} else {
		slots = max(1, min(len(m.Items), h-2-len(content)-1))
	}

	if len(m.Items) == 0 {
		content = append(content, ink(p.Muted, "no matching choices"))
	}
	start := max(0, min(m.Index-slots/2, len(m.Items)-slots))
	for i := start; i < min(len(m.Items), start+slots); i++ {
		content = append(content, choiceRow(m.Items[i], i == m.Index, inner, p))
	}
	hint := keyHints(cmp.Or(d.spec.Hint, "j/k or ↑/↓ · enter selects · esc cancels"), p)
	if m.Searching || m.Query != "" {
		hint = ink(p.Second, "/"+clean(m.Query)+"▏") + tip(ink(p.Second, " · "), "enter selects · esc resets", p)
	}
	if hint != "" {
		content = append(content, ansi.Truncate(hint, inner, "…"))
	}

	for i := range content {
		content[i] = " " + fit(content[i], inner) + " "
	}
	p.Border = p.Accent
	return frame(content, w, p, false, "", "")
}

// withValues colours the private values in the body of a question, so that the user sees which words of a call the
// assistant only knows by name.
func (a *App) withValues(spec plugin.Dialog) plugin.DialogBody {
	values := a.Variables
	if c := a.askedIn(spec.Invocation); c != nil && c.taken().prepared != nil {
		values = c.taken().prepared.variables
	}
	body := spec.Body
	body.Spans = slices.Clone(body.Spans)
	line, before := 0, 0
	for _, span := range values.LiteralSpans(strings.Join(body.Lines, "\n")) {
		place := func(offset int) plugin.SurfacePosition {
			for offset > before+utf8.RuneCountInString(body.Lines[line]) {
				before += utf8.RuneCountInString(body.Lines[line]) + 1
				line++
			}
			return plugin.SurfacePosition{Line: line, Column: offset - before}
		}
		start := place(span.Start)
		body.Spans = append(body.Spans, plugin.SurfaceSpan{Start: start, End: place(span.End), Style: plugin.SurfaceStyle{Foreground: "variable"}})
	}
	return body
}

// bodyRows wraps what a choice is about after a space where it can, and keeps every character: a command is decided on by
// what is shown of it.
func bodyRows(body plugin.DialogBody, width int, p palette) []string {
	rows := []string{}
	for i, line := range body.Lines {
		runes, from := []rune(line), 0
		for _, to := range append(lineBreaks(line, width), len(runes)) {
			spans := []plugin.SurfaceSpan{}
			for _, span := range body.Spans {
				start, end := 0, len(runes)
				if span.Start.Line == i {
					start = span.Start.Column
				}
				if span.End.Line == i {
					end = span.End.Column
				}
				if start, end = max(start, from)-from, min(end, to)-from; span.Start.Line <= i && span.End.Line >= i && start < end {
					span.Start, span.End = plugin.SurfacePosition{Column: start}, plugin.SurfacePosition{Column: end}
					spans = append(spans, span)
				}
			}
			rows, from = append(rows, styledSurfaceLine(string(runes[from:to]), 0, spans, p)), to
		}
	}
	return rows
}

// lineBreaks returns where a line has to go on in the next row, in runes. a tab counts as wide as it can be.
func lineBreaks(line string, width int) []int {
	var breaks []int
	position, column, after, at, word := 0, 0, 0, 0, false
	clusters := uniseg.NewGraphemes(line)
	for clusters.Next() {
		_, wide := displayCluster(clusters.Str(), 0)
		for column+wide > width && column > 0 {
			if after == 0 {
				after, at = position, column
			}
			breaks = append(breaks, after)
			column, after = column-at, 0
			word = column > 0
		}
		position += utf8.RuneCountInString(clusters.Str())
		column += wide
		if space := strings.TrimSpace(clusters.Str()) == ""; !space {
			word = true
		} else if word {
			after, at = position, column
		}
	}
	return breaks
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
