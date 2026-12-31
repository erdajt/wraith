package markdown

import (
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/config"
	"github.com/erdajt/wraith/internal/config/configtest"
)

func TestBlocksRenderWithoutMarkdownDelimiters(t *testing.T) {
	source := "# **heading**\n\n- item\n- [x] done\n> quoted\n\n````sh\nprintf '**literal**'\n```\n````\n"
	lines, blocks := Render(source, 50, configtest.Themed().Palette(), 0)
	text := plainRows(lines)

	for _, want := range []string{"heading", "• item", "☑ done", "│ quoted", "printf '**literal**'", "│ ```"} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in %s", want, text)
		}
	}

	if blocks != 1 || strings.Contains(text, "# **heading**") {
		t.Fatal("markdown syntax leaked")
	}
}

func TestTablesFitAndRetainValuesAtNarrowWidths(t *testing.T) {
	source := "| host | status |\n| --- | --- |\n| lab.internal | **open** |\n| 界 | closed |"

	for _, width := range []int{12, 80} {
		lines, _ := Render(source, width, configtest.Themed().Palette(), 0)
		text := plainRows(lines)

		for _, line := range lines {
			if ansi.StringWidth(line.Text) > width {
				t.Fatal("table overflow")
			}
		}

		if !strings.Contains(text, "closed") || !strings.Contains(text, "open") || !strings.Contains(text, "界") {
			t.Fatal("table content lost")
		}

		if strings.Contains(text, "**") || strings.Contains(text, "| ---") {
			t.Fatal("raw table delimiters")
		}
	}
}

func plainRows(rows []Row) string {
	var lines []string
	for _, row := range rows {
		lines = append(lines, row.Text)
	}
	return ansi.Strip(strings.Join(lines, "\n"))
}

// TestProseBreaksBetweenWordsAndCodeAtTheEdge wraps a sentence without cutting a word or leading a row with a
// space, keeps the cell of each row so a column still finds its character, and leaves code as it was written.
func TestProseBreaksBetweenWordsAndCodeAtTheEdge(t *testing.T) {
	rows, _ := Render("awaiting its report before requesting the line 53 change.\n```sh\nprintf 'one two three four five six'\n```", 24, configtest.Themed().Palette(), 0)
	var prose, code []string
	for _, row := range rows {
		text := ansi.Strip(row.Text)
		if row.Block >= 0 {
			code = append(code, text)
		} else {
			prose = append(prose, text)
		}
	}
	want := []string{"awaiting its report", "before requesting the", "line 53 change."}
	if !slices.Equal(prose, want) {
		t.Fatalf("prose rows %q, want %q", prose, want)
	}
	if rows[1].Cell != 20 || rows[2].Cell != 42 {
		t.Fatalf("wrapped rows lost their place in the line: cells %d and %d", rows[1].Cell, rows[2].Cell)
	}
	if joined := strings.Join(code, ""); !strings.Contains(joined, "│ printf 'one two three four five six'") {
		t.Fatalf("code did not keep its characters in place: %q", code)
	}

	long, cells := Lines("see "+strings.Repeat("x", 30)+" end", 10)
	if len(long) != 5 || long[0] != "see" || long[1] != strings.Repeat("x", 10) || long[4] != "end" || cells[1] != 4 || cells[4] != 35 {
		t.Fatalf("a word wider than a row is not broken on its own rows: %q %v", long, cells)
	}
}

// TestStructureReadsAtAGlance draws what makes an answer quick to scan: a title apart from its sections, numbers
// aligned to the right, a column aligned as its separator says, a verdict in the colour of what it says, and a
// warning led by its kind.
func TestStructureReadsAtAGlance(t *testing.T) {
	p := configtest.Themed().Palette()
	source := "# findings\n### open ports\n| port | service | hits | risk |\n| --- | :---: | --- | --- |\n| 22 | ssh | 4 | low |\n| 8080 | http | 1200 | critical |\n| 443 | https | 37 | mostly fine |\n> [!WARNING] 8080 serves an admin panel\n> it asks for no password\n\n> plain quote"
	rows, _ := Render(source, 80, p, 0)
	plain := make([]string, len(rows))
	for i, row := range rows {
		plain[i] = ansi.Strip(row.Text)
	}
	has := func(row int, colour string) bool {
		return strings.Contains(rows[row].Text, "\x1b["+config.ColorCode(colour, false))
	}
	if !has(0, p.Accent) || !has(1, p.Second) || has(1, p.Accent) {
		t.Fatalf("a title and a section are not told apart: %q %q", rows[0].Text, rows[1].Text)
	}
	for _, want := range []string{"│ port │ service │ hits │ risk        │", "│   22 │   ssh   │    4 │ low         │", "│ 8080 │  http   │ 1200 │ critical    │", "│  443 │  https  │   37 │ mostly fine │"} {
		if !slices.Contains(plain, want) {
			t.Fatalf("the table is not aligned as %q:\n%s", want, strings.Join(plain, "\n"))
		}
	}
	risk := func(row int) string {
		return rows[row].Text[strings.LastIndex(rows[row].Text[:strings.LastIndex(rows[row].Text, "│")], "│"):]
	}
	if !strings.Contains(risk(5), config.ColorCode(p.Muted, false)) || !strings.Contains(risk(6), config.ColorCode(p.Warn, false)) || strings.Contains(risk(7), config.ColorCode(p.Warn, false)) || strings.Contains(risk(7), config.ColorCode(p.Muted, false)) {
		t.Fatalf("a verdict is not in the colour of what it says: %q %q %q", risk(5), risk(6), risk(7))
	}
	if span := rows[5].Spans[0]; span.Column != 4 || span.Width != 2 {
		t.Fatalf("an aligned cell is not found where it is drawn: %+v", span)
	}
	last := len(rows) - 4
	if plain[last] != "│ warning 8080 serves an admin panel" || !has(last, p.Warn) || plain[last+1] != "│ it asks for no password" || !has(last+1, p.Warn) {
		t.Fatalf("a warning is not led by its kind, with what it says under it: %q %q", plain[last], plain[last+1])
	}
	if plain[last+3] != "│ plain quote" || has(last+3, p.Warn) {
		t.Fatalf("a quote after a warning is drawn as part of it: %q", plain[last+3])
	}
}

// TestTableALittleTooWideKeepsItsShape wraps the cells of the widest columns inside their columns, where a
// table that cannot be read that way still becomes a list of fields, and a quote keeps its bar on every row.
func TestTableALittleTooWideKeepsItsShape(t *testing.T) {
	p := configtest.Themed().Palette()
	source := "| tool | strength | trade-off |\n| --- | --- | --- |\n| nmap | host discovery and detailed service checks | slower for exhaustive port scans |\n| masscan | **high-speed** scanning across huge ranges | overkill for a /24 |"
	rows, _ := Render(source, 60, p, 0)
	plain := strings.Split(plainRows(rows), "\n")
	for i, row := range rows {
		if ansi.StringWidth(row.Text) != 60 {
			t.Fatalf("row %d is %d wide, not the width of the screen:\n%s", i, ansi.StringWidth(row.Text), strings.Join(plain, "\n"))
		}
	}
	text := strings.Join(plain, "\n")
	if !strings.HasPrefix(plain[0], "┌") || strings.Contains(text, "tool:") || strings.Count(text, "├") != 2 || !strings.Contains(text, "│ nmap    │ host discovery and") {
		t.Fatalf("the table lost its shape:\n%s", text)
	}
	found := false
	for _, row := range rows {
		if row.Source == 3 && row.Part == 1 {
			found = len(row.Spans) > 0 && row.Spans[0].Field == 1 && row.Spans[0].Cell > 0 && strings.Contains(row.Text, config.ColorCode(p.FG, false))
		}
	}
	if !found {
		t.Fatalf("the second line of a wrapped cell is not placed in its cell:\n%s", text)
	}

	if rows, _ = Render(source, 30, p, 0); !strings.Contains(plainRows(rows), "tool: nmap") {
		t.Fatalf("a table too wide to wrap is not a list of fields:\n%s", plainRows(rows))
	}

	rows, _ = Render("> one two three four five six seven eight nine ten", 20, p, 0)
	for i, row := range rows {
		if !strings.HasPrefix(ansi.Strip(row.Text), "│ ") || ansi.StringWidth(row.Text) > 20 || i > 0 && row.Cell == 0 {
			t.Fatalf("a quote lost its bar or its place on row %d: %q", i, ansi.Strip(row.Text))
		}
	}
}

// TestAWrappedLineKeepsItsColourOnEveryRow carries a colour over a break and ends it where the text ends it.
func TestAWrappedLineKeepsItsColourOnEveryRow(t *testing.T) {
	rows, _ := Lines("\x1b[90mran a command that is long\x1b[0m and plain after", 12)
	if len(rows) < 4 || rows[0] != "\x1b[90mran a\x1b[0m" || !strings.HasPrefix(rows[1], "\x1b[90m") || !strings.HasSuffix(rows[1], "\x1b[0m") {
		t.Fatalf("the colour did not reach the second row: %q", rows)
	}
	if last := rows[len(rows)-1]; strings.Contains(last, "\x1b[") {
		t.Fatalf("the colour ran past its end: %q", rows)
	}
}
