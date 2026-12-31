package markdown

import (
	"regexp"
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/config"
)

// cells splits a pipe-delimited table row and trims its cells.
func cells(line string) []string {
	parts := strings.Split(strings.Trim(strings.TrimSpace(line), "|"), "|")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return parts
}

// renderTable renders a table or narrow-screen field list and returns the consumed source lines.
func renderTable(lines []string, width int, p config.Palette, transform func(string) string) ([]Row, int) {
	rows := [][]string{cells(lines[0])}
	consumed := 2
	for consumed < len(lines) && strings.Contains(lines[consumed], "|") && strings.TrimSpace(lines[consumed]) != "" {
		row := cells(lines[consumed])
		if len(row) != len(rows[0]) {
			break
		}
		rows = append(rows, row)
		consumed++
	}

	widths := make([]int, len(rows[0]))
	for _, row := range rows {
		for i, cell := range row {
			widths[i] = max(widths[i], ansi.StringWidth(transform(inline(cell, p, "", 0))))
		}
	}
	sides := alignment(cells(lines[1]), rows)

	total := 1
	for _, w := range widths {
		total += w + 3
	}

	var out []Row
	wraps := false
	if total > width {
		if narrowed := narrow(widths, width-1-3*len(widths)); narrowed != nil && lowest(rows, narrowed, p, transform) <= tallest {
			widths, total, wraps = narrowed, width, true
		}
	}
	if total > width {
		for n, row := range rows[1:] {
			for i, cell := range row {
				label := transform(inline(rows[0][i], p, ";1", 0) + paint(p.Border, ": "))
				value := transform(inline(cell, p, "", 0))
				entry := Row{Text: label + value, Source: n + 2, Region: "table", Part: i + 1,
					Spans: []Span{{Column: ansi.StringWidth(label), Width: ansi.StringWidth(value), Field: i}},
					Copy:  []CopySpan{{Text: ansi.Strip(value), Offset: len(ansi.Strip(label)), Column: ansi.StringWidth(label), Width: ansi.StringWidth(value), Field: i}}}
				out = append(out, wrapTableRow(entry, width)...)

			}
			out = append(out, Row{Source: n + 2, Region: "table-gap"})
		}

		if len(rows) == 1 {
			entry := Row{Region: "table"}
			for i, cell := range rows[0] {
				if i > 0 {
					entry.Text += " · "
				}
				value := transform(inline(cell, p, ";1", 0))
				entry.Spans = append(entry.Spans, Span{Column: ansi.StringWidth(entry.Text), Width: ansi.StringWidth(value), Field: i})
				entry.Copy = append(entry.Copy, CopySpan{Text: ansi.Strip(value), Offset: len(ansi.Strip(entry.Text)), Column: ansi.StringWidth(entry.Text), Width: ansi.StringWidth(value), Field: i})
				entry.Text += value
			}
			out = append(out, wrapTableRow(entry, width)...)
		}
		return out, consumed
	}

	border := func(left, middle, right string) string {
		parts := make([]string, len(widths))
		for i, w := range widths {
			parts[i] = strings.Repeat("─", w+2)
		}
		return paint(p.Border, left+strings.Join(parts, middle)+right)
	}
	out = append(out, Row{Text: border("┌", "┬", "┐"), Region: "table-top"})

	for n, row := range rows {
		var line strings.Builder
		var spans []Span
		var copies []CopySpan
		column, offset := 2, len("│ ")
		line.WriteString(paint(p.Border, "│"))
		for i, cell := range row {
			flag := ""
			if n == 0 {
				flag = ";1"
			}
			toned := p
			if n > 0 {
				toned.FG = tone(cell, p)
			}
			rendered := transform(inline(cell, toned, flag, 0))
			room, before := widths[i]-ansi.StringWidth(rendered), 0
			switch {
			case room < 0:
				room = 0
			case i < len(sides) && sides[i] == "right":
				before = room
			case i < len(sides) && sides[i] == "center":
				before = room / 2
			}
			spans = append(spans, Span{Column: column + before, Width: ansi.StringWidth(rendered), Field: i})
			copies = append(copies, CopySpan{Text: ansi.Strip(rendered), Offset: offset + before, Column: column + before, Width: ansi.StringWidth(rendered), Field: i})
			column += widths[i] + 3
			offset += len(ansi.Strip(rendered)) + room + len(" │ ")
			line.WriteString(" " + strings.Repeat(" ", before) + rendered + strings.Repeat(" ", room-before+1) + paint(p.Border, "│"))
		}

		sourceLine := n + 1
		if n == 0 {
			sourceLine = 0
		}
		if wraps {
			if n > 1 {
				out = append(out, Row{Text: border("├", "┼", "┤"), Source: sourceLine, Region: "table-rule"})
			}
			out = append(out, wrapped(row, n, sourceLine, widths, sides, p, transform)...)
		} else {
			out = append(out, Row{Text: line.String(), Source: sourceLine, Region: "table", Spans: spans, Copy: copies})
		}
		if n == 0 {
			out = append(out, Row{Text: border("├", "┼", "┤"), Source: 1, Region: "table-separator"})
		}
	}

	out = append(out, Row{Text: border("└", "┴", "┘"), Source: consumed - 1, Region: "table-bottom"})
	return out, consumed
}

// numeric matches a cell that is a count, an amount or a share: such columns read best aligned to the right.
var numeric = regexp.MustCompile(`^[+-]?[0-9][0-9.,_]*\s?(%|[kKmMgGtT]?i?[bB]|ms|s|m|h|x)?$`)

// alignment says which side each column is aligned to: the side its separator names, or the right for a column
// of numbers that names none.
func alignment(separator []string, rows [][]string) []string {
	sides := make([]string, len(rows[0]))
	for i := range sides {
		mark := ""
		if i < len(separator) {
			mark = separator[i]
		}
		switch left, right := strings.HasPrefix(mark, ":"), strings.HasSuffix(mark, ":"); {
		case left && right:
			sides[i] = "center"
		case right:
			sides[i] = "right"
		case left:
			sides[i] = "left"
		default:
			sides[i] = "right"
			for _, row := range rows[1:] {
				if cell := strings.TrimSpace(row[i]); cell != "" && cell != "-" && !numeric.MatchString(cell) {
					sides[i] = "left"
				}
			}
			if len(rows) < 2 {
				sides[i] = "left"
			}
		}
	}
	return sides
}

// tone colours a cell that is nothing but a verdict, so a column of them reads at a glance. a cell that says
// more than the one word keeps the text colour.
func tone(cell string, p config.Palette) string {
	switch strings.ToLower(strings.Trim(strings.TrimSpace(cell), "*_`")) {
	case "critical", "high", "fail", "failed", "error", "no", "✗", "✘":
		return p.Warn
	case "ok", "pass", "passed", "yes", "done", "fixed", "✓", "✔":
		return p.Accent
	case "medium", "partial", "warning", "⚠":
		return p.Second
	case "low", "info", "none", "n/a", "unknown", "-", "—":
		return p.Muted
	}
	return p.FG
}

// tallest is how many lines a wrapped row may take before the table is better read as a list of fields.
const tallest = 5

// narrow shares the room among the columns: the widest give way first, and none is left too thin to read.
func narrow(natural []int, room int) []int {
	const least = 8
	if room < least*len(natural) {
		return nil
	}
	widths := append([]int{}, natural...)
	for {
		sum, widest := 0, 0
		for i, w := range widths {
			sum += w
			if w > widths[widest] {
				widest = i
			}
		}
		if sum <= room {
			return widths
		}
		widths[widest]--
	}
}

// styled renders one cell: a header in bold, a verdict in the colour of what it says.
func styled(cell string, n int, p config.Palette, transform func(string) string) (string, string) {
	toned, flag := p, ""
	if n == 0 {
		flag = ";1"
	} else {
		toned.FG = tone(cell, p)
	}
	return transform(inline(cell, toned, flag, 0)), "\x1b[" + config.ColorCode(toned.FG, false) + flag + "m"
}

// lowest is the number of lines the tallest row takes at these widths.
func lowest(rows [][]string, widths []int, p config.Palette, transform func(string) string) int {
	lines := 1
	for n, row := range rows {
		for i, cell := range row {
			text, _ := styled(cell, n, p, transform)
			parts, _ := Lines(text, widths[i])
			lines = max(lines, len(parts))
		}
	}
	return lines
}

// wrapped draws one table row whose cells wrap inside their columns, as the lines it takes.
func wrapped(row []string, n, source int, widths []int, sides []string, p config.Palette, transform func(string) string) []Row {
	type cell struct {
		rows  []Row
		style string
	}
	parts := make([]cell, len(row))
	height := 1
	for i, text := range row {
		rendered, style := styled(text, n, p, transform)
		lines := TextRows(rendered, widths[i], 0, 0)
		parts[i] = cell{lines, style}
		height = max(height, len(lines))
	}

	var out []Row
	for k := 0; k < height; k++ {
		var line strings.Builder
		var spans []Span
		var copies []CopySpan
		column, offset := 2, len("│ ")
		line.WriteString(paint(p.Border, "│"))
		for i, part := range parts {
			text, at := "", 0
			if k < len(part.rows) {
				text, at = part.style+part.rows[k].Text+reset, part.rows[k].Cell
			}
			room, before := max(0, widths[i]-ansi.StringWidth(text)), 0
			switch {
			case i < len(sides) && sides[i] == "right":
				before = room
			case i < len(sides) && sides[i] == "center":
				before = room / 2
			}
			if k < len(part.rows) {
				spans = append(spans, Span{Column: column + before, Width: ansi.StringWidth(text), Field: i, Cell: at})
				for _, span := range part.rows[k].Copy {
					span.Column, span.Field = column+before+span.Column, i
					span.Offset += offset + before
					copies = append(copies, span)
				}
			}
			column += widths[i] + 3
			offset += len(ansi.Strip(text)) + room + len(" │ ")
			line.WriteString(" " + strings.Repeat(" ", before) + text + strings.Repeat(" ", room-before+1) + paint(p.Border, "│"))
		}
		out = append(out, Row{Text: line.String(), Source: source, Region: "table", Part: k, Spans: spans, Copy: copies})
	}
	return out
}
