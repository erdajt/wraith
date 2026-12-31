package ui

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/vim"
	"github.com/rivo/uniseg"
)

type reader struct {
	Buffer *vim.Buffer
	Offset int
	Follow bool
}

// newReader creates a read-only text viewer with a normal-mode vim cursor.
func newReader(text string) *reader {
	b := vim.New()
	b.Text = []rune(text)
	b.Mode = "normal"
	return &reader{Buffer: b}
}

// key handles reader motions and returns copied text or a request to leave the viewer.
func (r *reader) key(k tea.KeyMsg, height int) (string, bool) {
	b := r.Buffer
	r.Follow = false

	if k.Type == tea.KeyRunes && len(k.Runes) > 1 && !k.Paste {
		copied := ""
		for _, ch := range k.Runes {
			text, exit := r.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{ch}}, height)
			if text != "" {
				copied = text
			}
			if exit {
				return copied, true
			}
		}
		return copied, false
	}

	key := k.String()
	if b.Mode == "search" {
		b.Key(key, string(k.Runes))
		return r.copied(), false
	}

	if (key == "q" || key == "i" || key == "esc") && b.Mode == "normal" && b.Pending == "" && b.Count == "" && b.OperatorCount == "" {
		return "", true
	}
	if key == "esc" {
		b.Key("esc", "")
		return "", false
	}

	pending := b.Pending
	if turnsPage(key) {
		key = pageStep(b, key, height)
	} else {
		allowed := strings.Contains("hjklwbeWBE0^$gG{}%fFtT;,vyVY/nN*#123456789", key) && len(key) == 1
		allowed = allowed || key == "up" || key == "down" || key == "left" || key == "right" || key == "home" || key == "end"
		allowed = allowed || (len(pending) > 0 && strings.Contains("fFtTia", pending[len(pending)-1:]))
		allowed = allowed || (key == "i" || key == "a") && (pending == "y" || pending == "" && b.Mode != "normal")
		allowed = allowed || key == "ctrl+v" || (key == "o" || key == "O") && b.Mode != "normal"
		if !allowed || k.Paste {
			return "", false
		}
	}

	b.Key(key, typed(key))
	return r.copied(), false
}

// copied is what the last key yanked.
func (r *reader) copied() string {
	if !r.Buffer.Yanked {
		return ""
	}
	return string(r.Buffer.Register)
}

// turnsPage reports whether a key moves by half of what is shown or all of it.
func turnsPage(key string) bool {
	return slices.Contains([]string{"ctrl+d", "pgdown", "ctrl+f", "ctrl+u", "pgup", "ctrl+b"}, key)
}

// pageStep turns such a key into a counted step down or up. an operator does not take it.
func pageStep(b *vim.Buffer, key string, height int) string {
	if b.Pending != "" {
		return key
	}
	count, _ := strconv.Atoi(b.Count)
	step := max(1, height/2)
	if key == "ctrl+f" || key == "ctrl+b" {
		step = max(1, height)
	}
	b.Count = strconv.Itoa(max(1, count) * step)
	if key == "ctrl+u" || key == "pgup" || key == "ctrl+b" {
		return "k"
	}
	return "j"
}

// typed is the character a key types, and nothing for a key that has a name instead.
func typed(key string) string {
	if utf8.RuneCountInString(key) != 1 {
		return ""
	}
	return key
}

// lines renders the cursor's viewport with search and visual-selection highlights.
func (r *reader) lines(width, height int, p palette) []string {
	return r.styledLines(width, height, p, true, nil)
}

// styledLines applies cached line styles beneath the reader's search, selection and cursor.
func (r *reader) styledLines(width, height int, p palette, focused bool, style func(int, string) string) []string {
	return r.projectedLines(width, height, p, focused, style, nil)
}

// a projection owns its viewport and maps display rows to source lines; -1 leaves a blank.
func (r *reader) projectedLines(width, height int, p palette, focused bool, style func(int, string) string, projection []int) []string {
	if width <= 0 || height <= 0 {
		return nil
	}
	b := r.Buffer
	at := min(b.Pos, len(b.Text))
	row, lineStart := rowsIn(b.Text[:at]), at
	for lineStart > 0 && b.Text[lineStart-1] != '\n' {
		lineStart--
	}
	count := row + rowsIn(b.Text[at:]) + 1
	column, _ := runeDisplayRange(lineAt(b.Text, lineStart), b.Pos-lineStart, b.Pos-lineStart)

	if projection == nil {
		if row < r.Offset {
			r.Offset = row
		}
		if row >= r.Offset+height {
			r.Offset = row - height + 1
		}
		r.Offset = max(0, min(r.Offset, max(0, count-height)))
	}
	source := func(display int) int {
		if projection == nil {
			return display
		}
		if display < 0 || display >= len(projection) {
			return -1
		}
		return projection[display]
	}
	starts := map[int]int{}
	for display := r.Offset; display < r.Offset+height; display++ {
		if i := source(display); i >= 0 && i < count {
			starts[i] = 0
		}
	}
	for i, at, found := 0, 0, 0; found < len(starts); i++ {
		if _, wanted := starts[i]; wanted {
			starts[i] = at
			found++
		}
		for at < len(b.Text) && b.Text[at] != '\n' {
			at++
		}
		at++
	}
	selected := b.Selections()
	out := make([]string, 0, height)
	for display := r.Offset; display < r.Offset+height; display++ {
		i := source(display)
		position, shown := starts[i]
		if !shown {
			out = append(out, strings.Repeat(" ", width))
			continue
		}

		line := lineAt(b.Text, position)
		size := utf8.RuneCountInString(line)
		styled := ink(p.FG, expandTabs(line, 0))
		if style != nil {
			styled = style(i, line)
		}
		horizontal := 0
		if i == row && column >= width {
			horizontal = column - width + 1
		}
		if focused && i == row && b.Mode == "insert" && column == ansi.StringWidth(styled) {
			styled += " "
		}
		styled = ansi.Cut(styled, horizontal, horizontal+width)
		styled = highlightMatches(styled, b.SearchQuery(), p, searchSource{line, horizontal})
		for _, part := range selected {
			start, end := max(0, part[0]-position), min(size, part[1]-position)
			if part[1] > position && start <= end {
				from, to := runeDisplayRange(line, start, end)
				from, to = max(0, from-horizontal), min(width, to-horizontal)
				if from < to {
					styled = highlightRange(styled, from, to, p.Second, p)
				}
			}
		}

		if focused && i == row {
			styled = cursorText(styled, column-horizontal, p)
		}
		out = append(out, fit(styled, width))
	}
	return out
}

// rowsIn counts the lines that end in a text.
func rowsIn(text []rune) (count int) {
	for _, r := range text {
		if r == '\n' {
			count++
		}
	}
	return count
}

// lineAt is the line of a text that starts at a character.
func lineAt(text []rune, start int) string {
	end := start
	for end < len(text) && text[end] != '\n' {
		end++
	}
	return string(text[start:end])
}

// runeDisplayRange expands rune bounds to complete grapheme cells for cursor and selection rendering.
func runeDisplayRange(text string, start, end int) (int, int) {
	left, right, position, cells := -1, -1, 0, 0
	clusters := uniseg.NewGraphemes(text)
	for clusters.Next() {
		next := position + utf8.RuneCountInString(clusters.Str())
		_, width := displayCluster(clusters.Str(), cells)
		if left < 0 && start < next {
			left = cells
		}
		if right < 0 && end <= next {
			right = cells
			if end > position {
				right += width
			}
		}
		position, cells = next, cells+width
	}
	if left < 0 {
		left = cells
	}
	if right < 0 {
		right = cells
	}
	return left, right
}

// display notation never changes canonical text or emits source terminal controls.
func displayCluster(text string, column int) (string, int) {
	if text == "\t" {
		width := 4 - column%4
		return strings.Repeat(" ", width), width
	}
	unsafe := func(r rune) bool {
		return unicode.IsControl(r) || r >= 0x202a && r <= 0x202e || r >= 0x2066 && r <= 0x2069
	}
	if strings.IndexFunc(text, unsafe) >= 0 {
		var out strings.Builder
		for _, r := range text {
			switch {
			case r < 32:
				out.WriteByte('^')
				out.WriteByte(byte(r) + 64)
			case r == 127:
				out.WriteString("^?")
			case unsafe(r):
				fmt.Fprintf(&out, "<%04x>", r)
			default:
				out.WriteRune(r)
			}
		}
		text = out.String()
	}
	return text, uniseg.StringWidth(text)
}

func expandTabs(text string, column int) string {
	var out strings.Builder
	clusters := uniseg.NewGraphemes(text)
	for clusters.Next() {
		text, width := displayCluster(clusters.Str(), column)
		out.WriteString(text)
		column += width
	}
	return out.String()
}
