package ui

import (
	"reflect"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/config"
	"github.com/erdajt/wraith/internal/terminal"
	"github.com/erdajt/wraith/internal/vim"
)

func TestPromptProjectionKeepsSourceRanges(t *testing.T) {
	for _, tt := range []struct {
		name, text string
		width, pos int
		focused    bool
		rows       []promptRow
		cursor     int
	}{
		{"empty", "", 4, 0, true, []promptRow{{" ", 0, 0}}, 0},
		{"wrap", "abcde", 4, 4, false, []promptRow{{"abcd", 0, 4}, {"e", 4, 5}}, 1},
		{"full end", "abcd", 4, 4, true, []promptRow{{"abcd", 0, 4}, {" ", 4, 4}}, 1},
		{"unfocused full end", "abcd", 4, 4, false, []promptRow{{"abcd", 0, 4}}, 0},
		{"full newline", "abcd\nx", 4, 5, false, []promptRow{{"abcd", 0, 4}, {"x", 5, 6}}, 1},
		{"newline cursor", "abcd\nx", 4, 4, true, []promptRow{{"abcd", 0, 4}, {" ", 4, 4}, {"x", 5, 6}}, 1},
		{"trailing newline", "abcd\n", 4, 5, true, []promptRow{{"abcd", 0, 4}, {" ", 5, 5}}, 1},
		{"unfocused trailing newline", "abcd\n", 4, 5, false, []promptRow{{"abcd", 0, 4}, {"", 5, 5}}, 1},
		{"crlf", "a\r\nb", 4, 3, false, []promptRow{{"a^M", 0, 2}, {"b", 3, 4}}, 1},
		{"tab", "a\tb", 4, 2, false, []promptRow{{"a   ", 0, 2}, {"b", 2, 3}}, 1},
		{"wrapped tab", "abc\tx", 3, 4, false, []promptRow{{"abc", 0, 3}, {"   ", 3, 4}, {"x", 4, 5}}, 2},
		{"wide", "abc界", 4, 3, true, []promptRow{{"abc", 0, 3}, {"界", 3, 4}}, 1},
		{"clipped wide", "界x", 1, 1, false, []promptRow{{"x", 0, 2}}, 0},
		{"combining", "abce\u0301x", 4, 4, true, []promptRow{{"abce\u0301", 0, 5}, {"x", 5, 6}}, 0},
		{"joined emoji", "abc👩‍💻x", 4, 4, true, []promptRow{{"abc", 0, 3}, {"👩‍💻x", 3, 7}}, 1},
		{"controls", "\x1b\u202e", 10, 0, false, []promptRow{{"^[<202e>", 0, 2}}, 0},
		{"no width", "text", 0, 0, true, nil, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			b := vim.New()
			b.Set(tt.text)
			b.Pos = tt.pos
			got := projectPrompt(b, tt.width, config.Default().Palette(), tt.focused)
			for i := range got.rows {
				if ansi.StringWidth(got.rows[i].text) > tt.width {
					t.Fatal("prompt row exceeds available width")
				}
				got.rows[i].text = ansi.Strip(got.rows[i].text)
			}
			if !reflect.DeepEqual(got.rows, tt.rows) || got.cursorRow != tt.cursor || b.String() != tt.text || b.Pos != tt.pos {
				t.Fatalf("projection %#v cursor %d, want %#v cursor %d", got.rows, got.cursorRow, tt.rows, tt.cursor)
			}
		})
	}
}

func TestPromptProjectionStylesCanonicalMatchesAndClusters(t *testing.T) {
	a := fixture(t)
	p := a.Config.Palette()
	a.Prompt.Set("xneedlex")
	a.Prompt.Key("esc", "")
	a.Prompt.Key("/", "")
	for _, r := range "needle" {
		a.Prompt.Key(string(r), string(r))
	}
	a.Prompt.Key("enter", "")
	a.Prompt.Pos = 7
	projection := projectPrompt(a.Prompt, 4, p, true)
	screen := terminal.NewScreen(4, 2, 0)
	screen.Feed([]byte(projection.rows[0].text + "\r\n" + projection.rows[1].text))
	for _, cell := range [][2]int{{1, 0}, {3, 0}, {0, 1}, {2, 1}} {
		if screen.Cells[cell[1]][cell[0]].Style.BG != color(p.Warn, true) {
			t.Fatal("canonical search match lost highlighting at a soft wrap")
		}
	}
	if screen.Cells[1][3].Style.BG != color(p.Accent, true) {
		t.Fatal("cursor lost its accent")
	}
	a.Prompt.Pos, a.Prompt.Anchor, a.Prompt.Mode = 1, 2, "visual"
	projection = projectPrompt(a.Prompt, 4, p, true)
	screen = terminal.NewScreen(4, 2, 0)
	screen.Feed([]byte(projection.rows[0].text + "\r\n" + projection.rows[1].text))
	if screen.Cells[0][1].Style.BG != color(p.Accent, true) || screen.Cells[0][2].Style.BG != color(p.Accent, true) || screen.Cells[0][3].Style.BG != color(p.Warn, true) {
		t.Fatal("cursor and selection did not take precedence over search")
	}
	a.Prompt.Set("\x1b")
	a.Prompt.Key("esc", "")
	a.Prompt.Key("/", "")
	a.Prompt.Key("^", "^")
	a.Prompt.Key("[", "[")
	a.Prompt.Key("enter", "")
	projection = projectPrompt(a.Prompt, 4, p, false)
	screen = terminal.NewScreen(4, 1, 0)
	screen.Feed([]byte(projection.rows[0].text))
	if screen.Cells[0][0].Text != "^" || screen.Cells[0][1].Text != "[" || screen.Cells[0][0].Style.BG == color(p.Warn, true) || screen.Cells[0][1].Style.BG == color(p.Warn, true) {
		t.Fatal("search matched display notation instead of canonical text")
	}
	a.Prompt.Set("\t\x1b")
	a.Prompt.Pos, a.Prompt.Anchor, a.Prompt.Mode = 0, 1, "visual"
	projection = projectPrompt(a.Prompt, 8, p, true)
	screen = terminal.NewScreen(8, 1, 0)
	screen.Feed([]byte(projection.rows[0].text))
	for x := 0; x < 6; x++ {
		if screen.Cells[0][x].Style.BG != color(p.Accent, true) {
			t.Fatal("selection did not cover the entire tab/control representation")
		}
	}
	a.Prompt.Set("one\ntwo\nthree\nfour\nfive")
	a.focus = "chat"
	if lines := a.promptLines(10); len(lines) != 4 || ansi.Strip(lines[0]) != "one" || strings.Contains(strings.Join(lines, ""), "five") {
		t.Fatal("unfocused prompt viewport no longer starts at its first row")
	}
}
