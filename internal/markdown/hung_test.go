package markdown

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/config/configtest"
)

// TestAWrappedListItemHangsUnderItsWords keeps the rows a list item wraps onto under its text, in its colour,
// and counts their cells from the text, not the indent.
func TestAWrappedListItemHangsUnderItsWords(t *testing.T) {
	p := configtest.Themed().Palette()
	rows, _ := Render("- one two three four five six seven\n  12. eight nine ten eleven twelve thirteen\nplain words that wrap round the edge", 20, p, 0)
	var shown []string
	for _, row := range rows {
		shown = append(shown, ansi.Strip(row.Text))
	}
	want := "• one two three four\n  five six seven\n  12. eight nine ten\n      eleven twelve\n      thirteen\nplain words that\nwrap round the edge"
	if got := strings.Join(shown, "\n"); got != want {
		t.Fatalf("the rows:\n%s\nwant:\n%s", got, want)
	}
	if second := rows[1]; second.Indent != 2 || second.Cell != 21 || rows[0].Indent != 0 || rows[4].Indent != 6 {
		t.Fatalf("the hung rows do not say where their text starts: %+v %+v", rows[0], second)
	}

	styled, _, _ := hungLines("\x1b[31m  ⎿ red words that go on past the edge\x1b[0m", 16, 4, false)
	if len(styled) != 4 || !strings.HasPrefix(styled[1], "    \x1b[31m") || ansi.Strip(styled[1]) != "    that go on" {
		t.Fatalf("a hung row lost its colour or its place: %q", styled)
	}
	if narrow, _, _ := hungLines("ab  words that wrap", 8, 4, false); len(narrow) < 2 || strings.HasPrefix(narrow[len(narrow)-1], " ") {
		t.Fatalf("a narrow screen gave half its width to an indent: %q", narrow)
	}
}
