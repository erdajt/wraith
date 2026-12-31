package ui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/terminal"
)

func TestSurfaceBufferStylesPreserveTextAndReaderHighlights(t *testing.T) {
	p := fixture(t).Config.Palette()
	text := "a界e\u0301z"
	buffer := plugin.SurfaceBuffer{Lines: []string{text}, Spans: []plugin.SurfaceSpan{
		{Start: plugin.SurfacePosition{Line: 0, Column: 1}, End: plugin.SurfacePosition{Line: 0, Column: 4}, Style: plugin.SurfaceStyle{Foreground: "accent", Bold: true}},
		{Start: plugin.SurfacePosition{Line: 0, Column: 2}, End: plugin.SurfacePosition{Line: 0, Column: 4}, Style: plugin.SurfaceStyle{Foreground: "warn", Italic: true}},
	}}
	view := newReader(text)
	view.Buffer.Pos, view.Buffer.Search = 3, "界"
	frame := renderSurfaceBuffer(buffer, view, 10, 2, p, false)
	if ansi.Strip(frame[0]) != text+strings.Repeat(" ", 5) || !strings.Contains(frame[0], color(p.Accent, false)) || !strings.Contains(frame[0], color(p.Warn, true)) {
		t.Fatalf("styles changed text or lost search highlight: %q", frame[0])
	}
	view.Buffer.Mode, view.Buffer.Anchor, view.Buffer.Pos = "visual", 2, 3
	frame = renderSurfaceBuffer(buffer, view, 4, 1, p, true)
	if ansi.StringWidth(frame[0]) != 4 || !strings.Contains(frame[0], color(p.Second, true)) {
		t.Fatalf("wide cursor/selection escaped viewport: %q", frame[0])
	}
	if got := renderSurfaceBuffer(buffer, view, 0, 0, p, true); len(got) != 0 {
		t.Fatalf("zero-sized view produced rows: %v", got)
	}
}

func TestRuneDisplayRangeKeepsCombiningAndJoinedGlyphsTogether(t *testing.T) {
	for _, test := range []struct {
		text                 string
		start, end, from, to int
	}{
		{"a界z", 1, 2, 1, 3},
		{"ae\u0301z", 2, 3, 1, 2},
		{"ae\u0301z", 1, 2, 1, 2},
		{"a👩‍💻z", 2, 3, 1, 3},
		{"a界", 2, 2, 3, 3},
		{"a\t界\tz", 2, 4, 4, 8},
	} {
		from, to := runeDisplayRange(test.text, test.start, test.end)
		if from != test.from || to != test.to {
			t.Fatalf("%q [%d:%d] = [%d:%d], want [%d:%d]", test.text, test.start, test.end, from, to, test.from, test.to)
		}
	}
}

func TestSurfaceTabsUseFixedStopsWithoutChangingEditorText(t *testing.T) {
	p := fixture(t).Config.Palette()
	view := newReader("a\t界\tz")
	view.Buffer.Pos = 2
	buffer := plugin.SurfaceBuffer{Lines: []string{view.Buffer.String()}, Spans: []plugin.SurfaceSpan{{Start: plugin.SurfacePosition{Column: 1}, End: plugin.SurfacePosition{Column: 4}, Style: plugin.SurfaceStyle{Foreground: "accent"}}}}
	frame := renderSurfaceBuffer(buffer, view, 10, 1, p, true)
	if strings.ContainsRune(frame[0], '\t') || ansi.Strip(frame[0]) != "a   界  z " || view.Buffer.String() != "a\t界\tz" {
		t.Fatalf("tab rendering changed cells or canonical text: %q", frame[0])
	}
}

func TestSurfaceStylesExpandToWholeGraphemes(t *testing.T) {
	p := fixture(t).Config.Palette()
	for _, test := range []struct {
		text, glyph string
		start, end  int
	}{
		{"ae\u0301z", "e\u0301", 2, 3},
		{"a👩‍💻z", "👩‍💻", 2, 3},
	} {
		style := plugin.SurfaceStyle{Foreground: "accent"}
		got := styledSurfaceLine(test.text, 0, []plugin.SurfaceSpan{{Start: plugin.SurfacePosition{Column: test.start}, End: plugin.SurfacePosition{Column: test.end}, Style: style}}, p)
		if !strings.Contains(got, surfaceStyle(test.glyph, style, p)) || ansi.StringWidth(got) != ansi.StringWidth(test.text) {
			t.Fatalf("style split a grapheme: %q", got)
		}
	}
}

// TestAStyleWithoutABackgroundKeepsItsColour where the background it names is the one of the terminal.
func TestAStyleWithoutABackgroundKeepsItsColour(t *testing.T) {
	a := fixture(t)
	a.Config.Appearance.Background = "inherit"
	p := a.Config.Palette()
	screen := terminal.NewScreen(4, 1, 0)
	screen.Feed([]byte(surfaceStyle("text", plugin.SurfaceStyle{Foreground: "accent", Background: "bg", Bold: true}, p)))
	if style := screen.Cells[0][0].Style; style.FG != color(p.Accent, false) || style.BG != "" || !style.Bold {
		t.Fatalf("drawn as %+v", style)
	}
}

// TestAStyleWithoutABackgroundStandsOnTheOneOfTheTheme as the text beside it does.
func TestAStyleWithoutABackgroundStandsOnTheOneOfTheTheme(t *testing.T) {
	p := fixture(t).Config.Palette()
	span := plugin.SurfaceSpan{End: plugin.SurfacePosition{Column: 2}, Style: plugin.SurfaceStyle{Foreground: "accent"}}
	screen := terminal.NewScreen(6, 1, 0)
	screen.Feed([]byte(regionLines(plugin.SurfaceRegion{Lines: []string{"ab cd"}, Spans: []plugin.SurfaceSpan{span}}, 6, 1, p)[0]))
	for x, cell := range screen.Cells[0] {
		if cell.Style.BG != color(p.BG, true) {
			t.Fatalf("cell %d stands on %q", x, cell.Style.BG)
		}
	}
}
