package vim

import (
	"strings"
	"unicode"
)

// Pattern is what a search looks for: its text without regard to case, and only as a whole word between \< and \>.
type Pattern struct {
	text []rune
	word bool
}

// NewPattern reads a search as it was typed.
func NewPattern(query string) Pattern {
	if word, ok := strings.CutPrefix(query, `\<`); ok {
		if word, ok = strings.CutSuffix(word, `\>`); ok && word != "" {
			return Pattern{[]rune(word), true}
		}
	}
	return Pattern{text: []rune(query)}
}

// Len is the number of characters a match has.
func (p Pattern) Len() int { return len(p.text) }

// Matches reports whether a text has a match at a place.
func (p Pattern) Matches(text []rune, at int) bool {
	end := at + len(p.text)
	if len(p.text) == 0 || end > len(text) {
		return false
	}
	for i, r := range p.text {
		if !sameLetter(text[at+i], r) {
			return false
		}
	}
	return !p.word || (at == 0 || category(text[at-1]) != 1) && (end == len(text) || category(text[end]) != 1)
}

// sameLetter compares two characters without regard to case.
func sameLetter(a, b rune) bool {
	if a == b {
		return true
	}
	if a < 128 && b < 128 {
		return a|32 == b|32 && a|32 >= 'a' && a|32 <= 'z'
	}
	for r := unicode.SimpleFold(a); r != a; r = unicode.SimpleFold(r) {
		if r == b {
			return true
		}
	}
	return false
}

// find moves to the next match, wrapping around the buffer, and reports whether there is one.
func (b *Buffer) find(reverse bool) bool {
	pattern := NewPattern(b.Search)
	step := 1
	if reverse {
		step = -1
	}

	for n := 1; n <= len(b.Text); n++ {
		if p := (b.Pos + step*n + len(b.Text)) % len(b.Text); pattern.Matches(b.Text, p) {
			b.Pos = p
			return true
		}
	}
	return false
}

// searchFor begins to ask for a search. an operator before it applies up to the match.
func (b *Buffer) searchFor(op string) {
	b.Mode, b.query, b.operator = "search", "", op
}

// findWord searches for the word under the cursor, or the next one on the line, and nothing longer that holds it.
func (b *Buffer) findWord(reverse bool, n int) {
	a, end := b.Pos, b.lineEnd(b.Pos)
	for a < end && category(b.Text[a]) != 1 {
		a++
	}
	if b.failed = a == end; b.failed {
		return
	}
	a, z, _ := b.word(a, false, 1)

	b.Search, b.backward = `\<`+string(b.Text[a:z])+`\>`, reverse
	b.Pos = a
	for range n {
		b.find(reverse)
	}
}
