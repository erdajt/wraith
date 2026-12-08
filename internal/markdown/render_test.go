package markdown

import (
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/config"
)

func TestBlocksRenderWithoutMarkdownDelimiters(t *testing.T) {
	source := "# **heading**\n\n- item\n- [x] done\n> quoted\n\n````sh\nprintf '**literal**'\n```\n````\n"
	lines, blocks := Render(source, 50, config.Default().Palette(), 0)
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
		lines, _ := Render(source, width, config.Default().Palette(), 0)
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
	rows, _ := Render("awaiting its report before requesting the line 53 change.\n```sh\nprintf 'one two three four five six'\n```", 24, config.Default().Palette(), 0)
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
