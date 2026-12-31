package vim

import (
	"strings"
	"unicode"
)

// pendingKey consumes pending operators, text objects and character motions when recognized.
func (b *Buffer) pendingKey(key, text string, n int) bool {
	if b.Pending == "r" {
		if text != "" && b.Pos < len(b.Text) {
			b.save()
			b.Text[b.Pos] = []rune(text)[0]
		}

		b.Pending = ""
		return true
	}

	if b.findPending() && text != "" {
		pending, start := b.Pending, b.Pos
		motion := pending[len(pending)-1:]
		found := b.findCharacter(motion, []rune(text)[0], n)
		b.Pending, b.Count = "", ""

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
		if op := b.Pending[:len(b.Pending)-1]; key == "w" && op != "" {
			a, z := b.wordBounds()
			if strings.HasSuffix(b.Pending, "a") {
				for z < len(b.Text) && unicode.IsSpace(b.Text[z]) {
					z++
				}
			}

			b.Pending = ""
			b.apply(op, a, z, false)
		} else {
			b.Pending = ""
		}

		b.Count = ""
		return true
	}

	if b.Pending == "d" || b.Pending == "c" || b.Pending == "y" {
		op := b.Pending

		if len(key) == 1 && strings.Contains("fFtTiag", key) {
			b.Pending += key
			return true
		}

		b.Pending = ""
		b.Count = ""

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
		switch key {
		case "j", "down", "k", "up", "G":
			if key == "G" || end != start {
				b.applyLines(op, min(start, end), max(start, end))
			}
		case "%":
			if end != start {
				b.apply(op, min(start, end), max(start, end)+1, false)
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
				b.applyMotion(op, end)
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

// applyLines applies an operator to the whole lines from the one that holds a to the one that holds z. changed lines
// leave an empty one, deleted lines at the end of the text take the break before them along, and what is copied ends
// with a break.
func (b *Buffer) applyLines(op string, a, z int) {
	a, z = b.lineStart(a), b.lineEnd(z)
	if op == "c" {
		b.apply(op, a, z, true)
		return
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
		b.Pos = b.lineStart(b.Pos)
		b.clamp()
	}
}
