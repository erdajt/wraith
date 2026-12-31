package ui

import (
	"reflect"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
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
	if lines := a.promptViewport(50, 4).rows; len(lines) != 4 || ansi.Strip(lines[0].text) != "one" || ansi.Strip(lines[3].text) != "four" {
		t.Fatal("unfocused prompt viewport no longer starts at its first row")
	}
}

func TestPromptProjectionCacheTracksCurrentSourceAndStyle(t *testing.T) {
	a := fixture(t)
	a.Prompt.Set("abcd")
	old := a.projectedPrompt(3)
	a.projectedPrompt(4)
	if again := a.projectedPrompt(3); &again.rows[0] != &old.rows[0] {
		t.Fatal("alternating the two measured widths rebuilt the projection")
	}
	a.projectedPrompt(0)
	if again := a.projectedPrompt(3); &again.rows[0] != &old.rows[0] {
		t.Fatal("an unusable width discarded valid current rows")
	}
	a.Prompt.Text[0] = '界'
	changed := a.projectedPrompt(3)
	if ansi.Strip(changed.rows[0].text) != "界b" || ansi.Strip(old.rows[0].text) != "abc" || old.rows[0].end != 3 {
		t.Fatal("source mutation reused stale rows or changed a retained projection")
	}
	a.Prompt = vim.New()
	a.Prompt.Set("xy")
	a.Prompt.Pos = 0
	a.projectedPrompt(0)
	if len(a.promptCache.rows[0].rows) != 0 || string(a.promptCache.text) != "xy" {
		t.Fatal("invalid width retained an obsolete source")
	}
	a.projectedPrompt(5)
	a.projectedPrompt(6)
	if a.promptCache.width != [2]int{6, 5} {
		t.Fatal("cache retained more than the latest two measured widths")
	}
}

func TestPromptCacheInvalidatesEachRenderingInput(t *testing.T) {
	for _, tt := range []struct {
		name       string
		change     func(*App)
		column     int
		background func(palette) string
	}{
		{"cursor", func(a *App) { a.Prompt.Pos = 1 }, 1, func(p palette) string { return color(p.Accent, true) }},
		{"selection", func(a *App) { a.Prompt.Mode, a.Prompt.Anchor = "visual", 1 }, 1, func(p palette) string { return color(p.Accent, true) }},
		{"focus", func(a *App) { a.focus = "chat" }, 0, func(palette) string { return "" }},
		{"command", func(a *App) { a.commandMode = true }, 0, func(palette) string { return "" }},
		{"search mode", func(a *App) { a.searchMode = true }, 0, func(palette) string { return "" }},
		{"query", func(a *App) {
			a.Prompt.Key("/", "")
			a.Prompt.Key("y", "y")
			a.Prompt.Key("enter", "")
			a.Prompt.Pos = 0
		}, 1, func(p palette) string { return color(p.Warn, true) }},
		{"palette", func(a *App) { a.Config.Theme = "rose-pine" }, 0, func(p palette) string { return color(p.Accent, true) }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			a := fixture(t)
			a.Config.Theme = "catppuccin-mocha"
			a.Prompt.Set("xy")
			a.Prompt.Mode, a.Prompt.Pos = "normal", 0
			before := a.projectedPrompt(4)
			old := terminal.NewScreen(4, 1, 0)
			old.Feed([]byte(before.rows[0].text))
			tt.change(a)
			got := a.projectedPrompt(4)
			screen := terminal.NewScreen(4, 1, 0)
			screen.Feed([]byte(got.rows[0].text))
			want := tt.background(a.Config.Palette())
			if old.Cells[0][tt.column].Style.BG == want {
				t.Fatal("test did not change the observed rendering dependency")
			}
			if screen.Cells[0][tt.column].Style.BG != want {
				t.Fatal("cache retained stale rendering after the input changed")
			}
		})
	}
}

// TestABlockIsShownInTheDraftAndInABuffer in its columns alone, and one that is copied from a buffer is put as a block.
func TestABlockIsShownInTheDraftAndInABuffer(t *testing.T) {
	a := fixture(t)
	p, block := a.Config.Palette(), tea.KeyMsg{Type: tea.KeyCtrlV}
	shown := func(lines []string, bg string) (out string) {
		for _, line := range lines {
			screen := terminal.NewScreen(6, 1, 0)
			screen.Feed([]byte(line))
			for _, cell := range screen.Cells[0] {
				if cell.Style.BG == color(bg, true) {
					out += cell.Text
				}
			}
			out += "|"
		}
		return out
	}

	a.focus = "prompt"
	a.Prompt.Set("abcd\nx\nefgh")
	a.key(tea.KeyMsg{Type: tea.KeyEsc})
	a.key(key("ggll"))
	a.key(block)
	draft := func() string {
		rows := a.projectedPrompt(6).rows
		return shown([]string{rows[0].text, rows[1].text, rows[2].text}, p.Accent)
	}
	a.key(key("jjh"))
	if got := draft(); got != "bc||fg|" {
		t.Fatalf("the draft shows %q", got)
	}
	a.key(key("$"))
	if got := draft(); got != "cd||gh|" {
		t.Fatalf("up to the end the draft shows %q", got)
	}

	r := newReader("abcd\nefgh")
	r.key(key("l"), 4)
	r.key(block, 4)
	r.key(key("jl"), 4)
	if got := shown(r.lines(6, 2, p), p.Second); got != "bc|f|" {
		t.Fatalf("the buffer shows %q", got)
	}
	r.key(key("y"), 4)
	a.copyYanked(r.Buffer)
	a.Prompt.Set("1\n2")
	a.key(tea.KeyMsg{Type: tea.KeyEsc})
	if a.key(key("ggp")); a.Prompt.String() != "1bc\n2fg" {
		t.Fatalf("the block was put as %q", a.Prompt.String())
	}
	a.copyText("x\ny", false)
	if a.key(key("ggP")); a.Prompt.String() != "x\ny1bc\n2fg" {
		t.Fatalf("other text was put as %q", a.Prompt.String())
	}
}
