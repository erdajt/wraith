package ui

import (
	"strings"
	"unicode"

	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/config"
)

type palette = config.Palette

const reset = "\x1b[0m"

// color writes a color as a foreground or background terminal parameter.
func color(c string, bg bool) string { return config.ColorCode(c, bg) }

// paint is the palette that is shown, with what it was made from.
type paint struct {
	given  palette
	tips   bool
	behind string
	colors palette
}

// palette gives the colors that are shown. they are worked out once for each change of what they come from. while a theme
// may still come with its package, the last ones stay.
func (a *App) palette() palette {
	chosen, known := a.chosenTheme()
	next := paint{given: chosen, tips: a.Config.Tips, behind: a.Config.Appearance.Background}
	if !known && a.awaitsTheme() {
		next.given = a.painted.given
	}
	next.colors = a.painted.colors
	if next != a.painted {
		next.colors = a.Config.Resolve(next.given)
		a.painted = next
	}
	return a.painted.colors
}

// ink wraps text in a foreground color followed by a style reset.
func ink(c, text string) string { return "\x1b[" + color(c, false) + "m" + text + reset }

// bold wraps text in bold foreground styling followed by a reset.
func bold(c, text string) string { return "\x1b[1;" + color(c, false) + "m" + text + reset }

// over starts text that is drawn on a color. it ends what the text around it is, which may be faint.
func over(c string, p palette) string {
	return "\x1b[22;" + color(p.Ink, false) + ";" + color(c, true) + "m"
}

// diffLine colors one line of a unified diff with the terminal's own green and red: what is added, what is
// removed, and muted for the rest.
func diffLine(p palette, line string) string {
	switch {
	case strings.HasPrefix(line, "+"):
		return "\x1b[32m" + line + reset
	case strings.HasPrefix(line, "-"):
		return "\x1b[31m" + line + reset
	case strings.HasPrefix(line, "@@"):
		return ink(p.Second, line)
	}
	return ink(p.Muted, line)
}

// clean removes terminal controls and bidirectional overrides while preserving line breaks.
func clean(s string) string {
	return strings.ReplaceAll(cleanText(s), "\t", " ")
}

func cleanText(s string) string {
	s = ansi.Strip(s)
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return r
		}
		if unicode.IsControl(r) || r >= 0x202a && r <= 0x202e || r >= 0x2066 && r <= 0x2069 {
			return -1
		}
		return r
	}, s)
}

// fit flattens, truncates and pads styled text to a display width.
func fit(s string, w int) string {
	if w <= 0 {
		return ""
	}
	s = strings.ReplaceAll(s, "\n", " ")
	s = ansi.Truncate(s, w, "")
	return s + strings.Repeat(" ", max(0, w-ansi.StringWidth(s)))
}

// base fills a row and restores its base palette after nested style resets.
func base(p palette, s string, w int) string {
	background := color(p.BG, true)
	if background == "" {
		background = "49"
	}
	style := "\x1b[0;" + color(p.FG, false) + ";" + background + "m"
	return style + strings.ReplaceAll(fit(s, w), reset, style) + reset
}
