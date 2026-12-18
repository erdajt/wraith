package ui

import (
	"strings"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
	"github.com/mattn/go-runewidth"
	"github.com/rivo/uniseg"
)

type searchSource struct {
	text   string
	offset int
}

// highlightRange highlights a display-column range while retaining styles outside it.
func highlightRange(text string, start, end int, colorValue string, p palette) string {
	foreground := p.BG
	if foreground == "" {
		foreground = "#101419"
	}
	style := "\x1b[" + color(foreground, false) + ";" + color(colorValue, true) + "m"
	return ansi.Cut(text, 0, start) + style + ansi.Strip(ansi.Cut(text, start, end)) + reset + ansi.Cut(text, end, ansi.StringWidth(text))
}

// highlightMatches highlights case-insensitive matches using display widths for rune positions.
func highlightMatches(text, query string, p palette, source ...searchSource) string {
	needle := []rune(query)
	if len(needle) == 0 {
		return text
	}
	runes := []rune(ansi.Strip(text))
	var left, right []int
	offset, width := 0, ansi.StringWidth(text)
	if len(source) > 0 {
		runes, offset = []rune(source[0].text), source[0].offset
		left, right = make([]int, len(runes)), make([]int, len(runes))
		position, column := 0, 0
		clusters := uniseg.NewGraphemes(source[0].text)
		for clusters.Next() {
			_, size := displayCluster(clusters.Str(), column)
			next := position + utf8.RuneCountInString(clusters.Str())
			for i := position; i < next; i++ {
				left[i], right[i] = column, column+size
			}
			position, column = next, column+size
		}
	}
	var ranges [][2]int
	for i := len(runes) - len(needle); i >= 0; i-- {
		if strings.EqualFold(string(runes[i:i+len(needle)]), query) {
			var start, end int
			if left != nil {
				start, end = left[i]-offset, right[i+len(needle)-1]-offset
			} else {
				start = runewidth.StringWidth(string(runes[:i]))
				end = start + runewidth.StringWidth(string(runes[i:i+len(needle)]))
			}
			start, end = max(0, start), min(width, end)
			if start >= end {
				continue
			}
			if n := len(ranges); n > 0 && end >= ranges[n-1][0] {
				ranges[n-1][0] = start
			} else {
				ranges = append(ranges, [2]int{start, end})
			}
		}
	}
	for _, span := range ranges {
		text = highlightRange(text, span[0], span[1], p.Warn, p)
	}
	return text
}
