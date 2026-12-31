package vim

import "unicode"

var brackets = map[string][2]rune{
	"(": {'(', ')'}, ")": {'(', ')'}, "b": {'(', ')'}, "{": {'{', '}'}, "}": {'{', '}'}, "B": {'{', '}'},
	"[": {'[', ']'}, "]": {'[', ']'}, "<": {'<', '>'}, ">": {'<', '>'},
}

// object finds the text object a key names at a place, and whether it is whole lines.
func (b *Buffer) object(key string, at int, around bool, n int) (a, z int, line, found bool) {
	switch key {
	case "w":
		a, z, found = b.word(at, around, n)
	case "p":
		a, z, found = b.paragraphLines(at, around, n)
		line = true
	case `"`, "'", "`":
		a, z, found = b.quoted(at, []rune(key)[0], around)
	default:
		if pair, ok := brackets[key]; ok {
			return b.bracketed(at, pair, around, n)
		}
	}
	return a, z, line, found
}

// textObject applies an operator to the text object a key names.
func (b *Buffer) textObject(op, key string, around bool, n int) {
	a, z, line, found := b.object(key, b.Pos, around, n)
	switch b.failed = !found; {
	case !found:
	case line:
		b.applyLines(op, a, z-1)
	case a < z || op == "c":
		b.apply(op, a, z, false)
	}
}

// selectObject selects the text object a key names. where something is selected already, a word or paragraph is added
// to it, and brackets give way to the pair around them.
func (b *Buffer) selectObject(key string, around bool, n int) {
	at, begun, back := b.Pos, b.Anchor != b.Pos, b.Pos < b.Anchor
	adds := begun && (key == "w" || key == "p")
	if adds && back {
		at--
	} else if adds {
		at++
	}
	if b.missed = at < 0 || at > len(b.Text); b.missed {
		b.failed = true
		return
	}

	a, z, _, found := b.object(key, at, around, n)
	if _, pair := brackets[key]; pair && begun {
		left, right := b.Selection()
		for found && a >= left && z <= right {
			n++
			a, z, _, found = b.object(key, at, around, n)
		}
	}
	if b.missed = !found || a >= z; b.missed {
		b.failed = true
		return
	}

	if b.Mode != "visual-block" || key != "w" {
		b.Mode = "visual"
	}
	if key == "p" {
		b.Mode = "visual-line"
	}
	if adds && back {
		b.Pos = a
		return
	}
	if !adds {
		b.Anchor = a
	}
	b.Pos = z - 1
	b.clamp()
}

// word is a run of one kind of characters on the line, around it with the blanks after it or else those before it.
func (b *Buffer) word(at int, around bool, n int) (int, int, bool) {
	start, end := b.lineStart(at), b.lineEnd(at)
	if at >= end {
		return at, at, true
	}
	run := func(p int) int {
		for kind := category(b.Text[p]); p < end && category(b.Text[p]) == kind; {
			p++
		}
		return p
	}

	a, z := at, at
	blank, both := category(b.Text[at]) == 0, false
	for a > start && category(b.Text[a-1]) == category(b.Text[at]) {
		a--
	}
	for ; n > 0 && z < end; n-- {
		z = run(z)
		if both = around && z < end && (blank || category(b.Text[z]) == 0); both {
			z = run(z)
		}
	}
	if !around || both || blank {
		return a, z, !around || both
	}

	before := a
	for before > start && category(b.Text[before-1]) == 0 {
		before--
	}
	if before > start {
		a = before
	}
	return a, z, true
}

// quoted is the text between two quotes on the line, around it with the quotes and the blanks after or before them.
func (b *Buffer) quoted(at int, quote rune, around bool) (int, int, bool) {
	start, end := b.lineStart(at), b.lineEnd(at)
	next := func(p int, escapes bool) int {
		for ; p < end; p++ {
			if escapes && b.Text[p] == '\\' {
				p++
			} else if b.Text[p] == quote {
				return p
			}
		}
		return end
	}

	a, z := at, end
	if at < end && b.Text[at] == quote {
		// only the quotes before it tell whether it opens or closes
		a = next(start, false)
		for z = next(a+1, true); z < at; z = next(a+1, true) {
			a = next(z+1, false)
		}
	} else {
		for a--; a >= start; a-- {
			slashes := 0
			for a-slashes > start && b.Text[a-slashes-1] == '\\' {
				slashes++
			}
			if b.Text[a] == quote && slashes%2 == 0 {
				break
			}
		}
		if a < start {
			a = next(at, false)
		}
		z = next(a+1, true)
	}
	if z >= end {
		return at, at, false
	}
	if !around {
		return a + 1, z, true
	}

	z++
	if z < end && category(b.Text[z]) == 0 {
		for z < end && category(b.Text[z]) == 0 {
			z++
		}
		return a, z, true
	}
	for a > start && category(b.Text[a-1]) == 0 {
		a--
	}
	return a, z, true
}

// bracketed is what the n-th pair of brackets around a place holds, around it with the brackets. what stands on lines
// of its own between them is whole lines. a place outside of any takes the next pair, unless a selection grows.
func (b *Buffer) bracketed(at int, pair [2]rune, around bool, n int) (a, z int, line, found bool) {
	open, close := pair[0], pair[1]
	a = at
	if a >= len(b.Text) || b.Text[a] == close {
		a--
	}
	for depth := n; a >= 0; a-- {
		if b.Text[a] == close {
			depth++
		} else if b.Text[a] == open {
			if depth--; depth == 0 {
				break
			}
		}
	}
	if a < 0 {
		if n > 1 || b.Mode != "normal" && b.Anchor != b.Pos {
			return 0, 0, false, false
		}
		for a = at; a < len(b.Text) && b.Text[a] != open; a++ {
			if a > at && b.Text[a] == close {
				return 0, 0, false, false
			}
		}
		if a >= len(b.Text) {
			return 0, 0, false, false
		}
	}
	z = a + 1
	for depth := 1; ; z++ {
		if z == len(b.Text) {
			return 0, 0, false, false
		}
		if b.Text[z] == open {
			depth++
		} else if b.Text[z] == close {
			if depth--; depth == 0 {
				break
			}
		}
	}
	if around {
		return a, z + 1, false, true
	}

	a++
	last := z
	for open == '{' && last > a && (b.Text[last-1] == ' ' || b.Text[last-1] == '\t') {
		last--
	}
	own := b.Text[a] == '\n'
	if own {
		a++
	}
	if last > a && b.Text[last-1] == '\n' {
		z = last
		if !own {
			z--
		}
		return a, z, own, true
	}
	return min(a, z), z, false, true
}

// paragraphLines are the lines around a place that are all blank or all not, around them with the blank ones after
// them, or before them at the end.
func (b *Buffer) paragraphLines(at int, around bool, n int) (int, int, bool) {
	above := func(a int, blank bool) int {
		for a > 0 && b.blankLine(b.lineStart(a-1)) == blank {
			a = b.lineStart(a - 1)
		}
		return a
	}
	below := func(z int, blank bool) int {
		for z < len(b.Text) && b.blankLine(z+1) == blank {
			z = b.lineEnd(z + 1)
		}
		return z
	}

	blank := b.blankLine(b.lineStart(at))
	a, z := above(b.lineStart(at), blank), below(b.lineEnd(at), blank)
	if !around {
		for ; n > 1 && z < len(b.Text); n-- {
			blank = !blank
			z = below(z, blank)
		}
		return a, z + 1, true
	}

	for ; ; n-- {
		end := below(z, !blank)
		if end == z {
			// a paragraph at the end takes the blank lines before it
			if !blank {
				a = above(a, true)
			}
			return a, z + 1, !blank
		}
		if z = end; n <= 1 || z == len(b.Text) {
			return a, z + 1, true
		}
		z = below(z, blank)
	}
}

// blankLine reports whether the line that starts at p has nothing but whitespace.
func (b *Buffer) blankLine(p int) bool {
	for ; p < len(b.Text) && b.Text[p] != '\n'; p++ {
		if !unicode.IsSpace(b.Text[p]) {
			return false
		}
	}
	return true
}
