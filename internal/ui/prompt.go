package ui

import (
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/vim"
	"github.com/rivo/uniseg"
)

type promptRow struct {
	text       string
	start, end int
}

type promptProjection struct {
	rows      []promptRow
	cursorRow int
}

type promptState struct {
	position, left, right int
	query                 string
	focused               bool
	palette               palette
}

type promptCache struct {
	state promptState
	text  []rune
	width [2]int
	rows  [2]promptProjection
}

func (a *App) projectedPrompt(width int) promptProjection {
	b := a.Prompt
	left, right := b.Selection()
	state := promptState{b.Pos, left, right, b.SearchQuery(), a.focus == "prompt" && !a.commandMode && !a.searchMode, a.Config.Palette()}
	c := &a.promptCache
	if c.state != state || !slices.Equal(c.text, b.Text) {
		*c = promptCache{state: state, text: slices.Clone(b.Text)}
	}
	if width < 1 {
		return promptProjection{}
	}
	for i, cached := range c.width {
		if width == cached {
			return c.rows[i]
		}
	}
	c.width[1], c.rows[1] = c.width[0], c.rows[0]
	c.width[0], c.rows[0] = width, projectPrompt(b, width, state.palette, state.focused)
	return c.rows[0]
}

func projectPrompt(b *vim.Buffer, width int, p palette, focused bool) promptProjection {
	var out promptProjection
	if width < 1 {
		return out
	}
	left, right := b.Selection()
	matches := make([]bool, len(b.Text))
	needle := []rune(b.SearchQuery())
	if len(needle) > 0 {
		for i := 0; i+len(needle) <= len(b.Text); i++ {
			if strings.EqualFold(string(b.Text[i:i+len(needle)]), string(needle)) {
				for j := i; j < i+len(needle); j++ {
					matches[j] = true
				}
			}
		}
	}

	var line strings.Builder
	start, position, column := 0, 0, 0
	flush := func(end int) {
		out.rows = append(out.rows, promptRow{line.String(), start, end})
		line.Reset()
		start, column = end, 0
	}
	write := func(source string, end int) {
		text, cells := displayCluster(source, column)
		if column > 0 && column+cells > width {
			flush(position)
			text, cells = displayCluster(source, 0)
		}
		if cells > width {
			text = ansi.Truncate(text, width, "")
			cells = ansi.StringWidth(text)
		}
		cursor := b.Pos >= position && b.Pos < end || position == end && b.Pos == position
		if cursor {
			out.cursorRow = len(out.rows)
		}
		switch {
		case focused && cursor || left < end && right > position:
			line.WriteString(highlightRange(text, 0, cells, p.Accent, p))
		case slices.Contains(matches[position:end], true):
			line.WriteString(highlightRange(text, 0, cells, p.Warn, p))
		default:
			line.WriteString(ink(p.FG, text))
		}
		column, position = column+cells, end
	}

	physical := strings.Split(string(b.Text), "\n")
	for i, source := range physical {
		clusters := uniseg.NewGraphemes(source)
		for clusters.Next() {
			text := clusters.Str()
			write(text, position+utf8.RuneCountInString(text))
		}
		if b.Pos == position {
			out.cursorRow = len(out.rows)
			if focused {
				write(" ", position)
			}
		}
		flush(position)
		if i < len(physical)-1 {
			position++
			start = position
		}
	}
	return out
}

func (a *App) promptLines(width int) []string {
	focused := a.focus == "prompt" && !a.commandMode && !a.searchMode
	projection := a.projectedPrompt(width)
	height, start := a.geometry().promptRows, 0
	if focused {
		start = max(0, projection.cursorRow-height+1)
	}
	var lines []string
	for _, row := range projection.rows[start:min(len(projection.rows), start+height)] {
		lines = append(lines, row.text)
	}
	return lines
}
