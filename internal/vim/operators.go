package vim

import (
	"slices"
	"strings"
	"unicode"
)

// pendingKey consumes pending operators, text objects and character motions when recognized.
func (b *Buffer) pendingKey(key, text string, n int) bool {
	if b.Pending == "r" && b.Mode == "visual-block" {
		b.Pending = ""
		if text != "" {
			ranges := b.Selections()
			b.replaceEach(ranges, func(_ int, part []rune) []rune { return []rune(strings.Repeat(text, len(part))) })
			b.Mode, b.Pos = "normal", ranges[0][0]
			b.clamp()
		}
		return true
	}
	if b.Pending == "r" {
		if end := b.Pos + n; text == "" || end > b.lineEnd(b.Pos) {
			b.failed = true
		} else {
			b.save()
			for i := b.Pos; i < end; i++ {
				b.Text[i] = []rune(text)[0]
			}
			b.Pos = end - 1
		}

		b.Pending = ""
		return true
	}

	if b.findPending() && text != "" {
		pending, start := b.Pending, b.Pos
		motion := pending[len(pending)-1:]
		b.LastFind = Find{motion, []rune(text)[0]}
		found := b.findCharacter(motion, b.LastFind.Target, n)
		b.Pending, b.Count, b.missed, b.failed = "", "", !found, !found

		if len(pending) == 2 && found {
			end := b.Pos
			b.Pos = start
			if motion == "f" || motion == "t" {
				end++
			}
			b.applyMotion(pending[:1], end)
		}

		return true
	}

	if strings.HasSuffix(b.Pending, "i") || strings.HasSuffix(b.Pending, "a") {
		op, around := b.Pending[:len(b.Pending)-1], strings.HasSuffix(b.Pending, "a")
		b.Pending, b.Count = "", ""
		if op == "" {
			b.selectObject(key, around, n)
		} else {
			b.textObject(op, key, around, n)
		}
		return true
	}

	if b.Pending != "" && strings.Contains("dcy><", b.Pending) {
		op := b.Pending

		if len(key) == 1 && strings.Contains("fFtTiag", key) {
			b.Pending += key
			return true
		}

		b.Pending = ""
		b.Count = ""

		if key == "/" {
			b.searchFor(op)
			return true
		}
		if key == op {
			b.applyLines(op, b.Pos, b.linesOn(n))
			return true
		}

		start := b.Pos
		if op == "c" && (key == "w" || key == "W") && start < len(b.Text) && !unicode.IsSpace(b.Text[start]) {
			classify := classifier(key)
			if start+1 == len(b.Text) || classify(b.Text[start+1]) != classify(b.Text[start]) {
				n--
			}
			key = map[string]string{"w": "e", "W": "E"}[key]
		}

		last := b.Pos
		if n > 1 && (key == "w" || key == "W") {
			b.motion(key, n-1)
			last, n = b.Pos, 1
		}
		end, known := b.motion(key, n)
		b.Pos = start
		b.failed = b.failed && !strings.Contains("hlwWeE", key[:1])
		switch key {
		case "j", "down", "k", "up", "G":
			if key == "G" || end != start {
				b.applyLines(op, min(start, end), max(start, end))
			}
		case "%":
			if end != start {
				b.apply(op, min(start, end), max(start, end)+1, false)
			}
		case ";", ",":
			if end > start {
				end++
			}
			if end != start {
				b.applyMotion(op, end)
			}
		case "l", "right":
			b.applyMotion(op, min(b.lineEnd(start), start+n))
		case "$", "end":
			b.applyMotion(op, b.lineEnd(end))
		case "w", "W":
			line := b.lineEnd(last)
			if line == last && op != "c" {
				line++
			}
			b.applyMotion(op, min(end, line))
		case "e", "E":
			b.applyMotion(op, min(len(b.Text), end+1))
		default:
			if known {
				b.applyUpTo(op, end)
			}
		}
		return true
	}

	if strings.HasSuffix(b.Pending, "g") {
		op := b.Pending[:len(b.Pending)-1]
		b.Pending, b.Count = "", ""
		if key == "g" {
			start := b.Pos
			b.Pos = 0
			b.Pos = b.lineStart(b.linesOn(n))
			if op != "" {
				b.applyLines(op, min(start, b.Pos), max(start, b.Pos))
			}
		}
		return true
	}

	return false
}

// linesOn is a place in the last of n lines from the one under the cursor.
func (b *Buffer) linesOn(n int) int {
	end := b.lineEnd(b.Pos)
	for ; n > 1 && end < len(b.Text); n-- {
		end = b.lineEnd(end + 1)
	}
	return end
}

// applyMotion applies an operator between the cursor and the end of a motion. a change of nothing still begins to type.
func (b *Buffer) applyMotion(op string, end int) {
	if end != b.Pos || op == "c" {
		b.apply(op, min(b.Pos, end), max(b.Pos, end), false)
	}
}

// applyUpTo applies an operator to a motion that may end at the start of a later line. it then stops before the break,
// or takes whole lines when it began at or before the first word of its own.
func (b *Buffer) applyUpTo(op string, end int) {
	a, z := min(b.Pos, end), max(b.Pos, end)
	switch {
	case z != b.lineStart(z) || a >= z:
		b.applyMotion(op, end)
	case a <= b.firstWord(a) || op == ">" || op == "<":
		b.applyLines(op, a, z-1)
	default:
		b.apply(op, a, z-1, false)
	}
}

// applyLines applies an operator to the whole lines from the one that holds a to the one that holds z. changed lines
// leave an empty one, deleted lines at the end of the text take the break before them along, and what is copied ends
// with a break. a yank leaves the cursor on a, one of a selection on its first line.
func (b *Buffer) applyLines(op string, a, z int) {
	if op == ">" || op == "<" {
		b.shift(op, a, z, 1)
		return
	}

	at := a
	a, z = b.lineStart(a), b.lineEnd(z)
	if op == "c" {
		b.apply(op, a, z, true)
		return
	}
	if b.Mode != "normal" {
		at = a
	}

	before := 0
	if z < len(b.Text) {
		z++
	} else if op == "d" && a > 0 {
		before = 1
	}
	b.apply(op, a-before, z, true)
	b.Register = b.Register[before:]
	if n := len(b.Register); n == 0 || b.Register[n-1] != '\n' {
		b.Register = append(b.Register, '\n')
	}
	if op == "d" {
		at = b.lineStart(b.Pos)
	}
	b.Pos = at
	b.clamp()
}

// shift moves the lines from the one that holds a to the one that holds z four columns to the right or left, as often
// as told. empty lines stay empty.
func (b *Buffer) shift(op string, a, z, times int) {
	b.vertical = false
	b.Mode = "normal"
	a, z = b.lineStart(a), b.lineEnd(z)
	indent := []rune(strings.Repeat("    ", times))
	lines := make([]rune, 0, z-a+len(indent))
	for start := a; start <= z; {
		end := b.lineEnd(start)
		if op == "<" {
			start += indented(b.Text[start:end], len(indent))
		} else if start < end {
			lines = append(lines, indent...)
		}
		lines = append(lines, b.Text[start:min(end+1, z)]...)
		start = end + 1
	}

	if !slices.Equal(lines, b.Text[a:z]) {
		b.save()
		b.Text = slices.Replace(b.Text, a, z, lines...)
	}
	b.Pos = a
	b.motion("^", 1)
}

// indented counts the blanks a line begins with that fill at most so many columns.
func indented(line []rune, width int) int {
	for i, column := 0, 0; ; i++ {
		switch {
		case i == len(line) || column >= width:
			return i
		case line[i] == '\t':
			column += 4 - column%4
		case line[i] == ' ':
			column++
		default:
			return i
		}
	}
}
