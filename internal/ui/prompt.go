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
	position int
	query    string
	focused  bool
	palette  palette
}

type promptCache struct {
	state    promptState
	selected [][2]int
	text     []rune
	width    [2]int
	rows     [2]promptProjection
}

func (a *App) projectedPrompt(width int) promptProjection {
	b := a.Prompt
	selected := b.Selections()
	state := promptState{b.Pos, b.SearchQuery(), a.focus == "prompt" && !a.commandMode && !a.searchMode, a.palette()}
	c := &a.promptCache
	if c.state != state || !slices.Equal(c.selected, selected) || !slices.Equal(c.text, b.Text) {
		*c = promptCache{state: state, selected: selected, text: slices.Clone(b.Text)}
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

	selected := b.Selections()
	matches := make([]bool, len(b.Text))
	if pattern := vim.NewPattern(b.SearchQuery()); pattern.Len() > 0 {
		for i := range b.Text {
			if pattern.Matches(b.Text, i) {
				for j := i; j < i+pattern.Len(); j++ {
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

		for len(selected) > 0 && selected[0][1] <= position {
			selected = selected[1:]
		}
		cursor := b.Pos >= position && b.Pos < end || position == end && b.Pos == position
		if cursor {
			out.cursorRow = len(out.rows)
		}
		switch {
		case focused && cursor || len(selected) > 0 && selected[0][0] < end:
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
