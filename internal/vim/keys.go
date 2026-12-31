package vim

import (
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Key applies one key. everything typed in insert mode is one step of undo with the change that began it.
func (b *Buffer) Key(key, text string) {
	// insert mode may have ended without a key
	if b.Mode != "insert" {
		b.step = 0
	}
	if key == "." && b.Mode == "normal" && b.Pending == "" {
		b.repeat()
		return
	}
	b.record(key, text)
	b.press(key, text)
	b.settle()
}

// press dispatches a key according to the current mode, count and pending operator.
func (b *Buffer) press(key, text string) {
	b.Yanked, b.missed = false, false
	vertical := key == "up" || key == "down" || b.Mode != "insert" && (key == "j" || key == "k")
	if b.Mode == "search" || b.Pending != "" || !vertical && !b.counting(key) {
		b.vertical = false
	}

	if key == "esc" {
		if b.Mode == "insert" {
			b.again()
			if b.Pos > b.lineStart(b.Pos) {
				b.Pos--
			}
		}
		b.Mode = "normal"
		b.Pending = ""
		b.Count, b.OperatorCount = "", ""
		b.clamp()
		return
	}

	if b.Mode == "search" {
		if key == "enter" {
			b.Search, b.backward = b.query, false
			b.Mode = "normal"
			start := b.Pos
			if found := b.find(false); found && b.operator != "" {
				end := b.Pos
				b.Pos = start
				b.applyUpTo(b.operator, end)
			}
			return
		}
		leaves := false
		if b.query, leaves = Line(b.query, key, text); leaves {
			b.Mode = "normal"
		}
		return
	}

	if b.Mode == "insert" {
		switch key {
		case "left", "right", "up", "down", "home", "end":
			b.times = 0
			if !b.repeating {
				b.step = 0
			}
		}

		switch key {
		case "backspace":
			if b.Pos > 0 {
				b.remove(b.Pos-1, b.Pos)
			}
		case "delete":
			if b.Pos < len(b.Text) {
				b.remove(b.Pos, b.Pos+1)
			}
		case "enter":
			b.Insert("\n")
		case "tab":
			b.Insert("    ")
		case "left":
			b.Pos = max(0, b.Pos-1)
		case "right":
			b.Pos = min(len(b.Text), b.Pos+1)
		case "up":
			b.moveVertical(-1)
		case "down":
			b.moveVertical(1)
		case "home":
			b.Pos = b.lineStart(b.Pos)
		case "end":
			b.Pos = b.lineEnd(b.Pos)
		default:
			if text != "" {
				b.Insert(text)
			}
		}
		return
	}

	if utf8.RuneCountInString(text) > 1 {
		b.Insert(text)
		b.clamp()
		return
	}

	if key == "ctrl+r" {
		b.restore(true)
		return
	}

	n := b.counted()
	if b.Pending == "r" || b.findPending() {
		b.pendingKey(key, text, n)
		if b.Pending == "" {
			b.Count, b.OperatorCount = "", ""
		}
		return
	}

	if b.counting(key) {
		if len(b.Count) < 4 {
			b.Count += key
		}
		return
	}

	if key == "G" && b.Count+b.OperatorCount != "" && strings.Contains("dcy><", b.Pending) {
		// with a count it goes to that line, as gg does
		b.Pending, key = b.Pending+"g", "g"
	}
	if b.pendingKey(key, text, n) {
		if b.Pending == "" {
			b.Count, b.OperatorCount = "", ""
		}
		return
	}

	b.Count = ""

	if b.Mode == "visual" || b.Mode == "visual-line" {
		if key == "x" || key == "X" {
			if key == "X" {
				b.Mode = "visual-line"
			}
			key = "d"
		}
		switch key {
		case "d", "c", "y":
			a, z := min(b.Anchor, b.Pos), max(b.Anchor, b.Pos)
			if b.Mode == "visual-line" {
				b.applyLines(key, a, z)
			} else {
				b.apply(key, a, z+1, false)
			}
			return
		case ">", "<":
			b.shift(key, min(b.Anchor, b.Pos), max(b.Anchor, b.Pos), n)
			return
		case "i", "a":
			b.Pending = key
			if n > 1 {
				b.Count = strconv.Itoa(n)
			}
			return
		}
	}

	switch key {
	case "i":
		b.Mode = "insert"
	case "a":
		b.Pos = min(b.lineEnd(b.Pos), b.Pos+1)
		b.Mode = "insert"
	case "I":
		b.Pos = b.firstWord(b.Pos)
		b.Mode = "insert"
	case "A":
		b.Pos = b.lineEnd(b.Pos)
		b.Mode = "insert"
	case "o":
		b.Pos = b.lineEnd(b.Pos)
		b.Insert("\n")
		b.Mode = "insert"
	case "O":
		b.Pos = b.lineStart(b.Pos)
		b.Insert("\n")
		b.Pos--
		b.Mode = "insert"
	case "v":
		if b.Mode == "visual" {
			b.Mode = "normal"
		} else {
			b.Mode = "visual"
			b.Anchor = b.Pos
		}
	case "V":
		b.Mode = "visual-line"
		b.Anchor = b.Pos
	case "d", "c", "y", ">", "<":
		b.Pending = key
		if n > 1 {
			b.OperatorCount = strconv.Itoa(n)
		}
	case "g", "r", "f", "F", "t", "T":
		b.Pending = key
		if n > 1 {
			b.Count = strconv.Itoa(n)
		}
	case "x":
		b.cut(b.Pos, min(b.lineEnd(b.Pos), b.Pos+n), false)
	case "X":
		b.cut(max(b.lineStart(b.Pos), b.Pos-n), b.Pos, false)
	case "s":
		b.apply("c", b.Pos, min(b.lineEnd(b.Pos), b.Pos+n), false)
	case "Y":
		b.applyLines("y", b.Pos, b.linesOn(n))
	case "D", "C":
		op := "d"
		if key == "C" {
			op = "c"
		}
		b.apply(op, b.Pos, b.lineEnd(b.Pos), false)
	case "S":
		b.apply("c", b.lineStart(b.Pos), b.lineEnd(b.Pos), false)
	case "p", "P":
		if len(b.Register) > 0 {
			r := append([]rune(nil), b.Register...)

			if b.Linewise {
				if !strings.HasSuffix(string(r), "\n") {
					r = append(r, '\n')
				}
				lines, below := strings.Repeat(string(r), n), 0
				if key == "p" {
					b.Pos = b.lineEnd(b.Pos)
					if b.Pos < len(b.Text) {
						b.Pos++
					} else {
						lines = "\n" + strings.TrimSuffix(lines, "\n")
						below = 1
					}
				} else {
					b.Pos = b.lineStart(b.Pos)
				}
				at := b.Pos
				b.Insert(lines)
				b.Pos = at + below
				b.clamp()
				break
			}
			if key == "p" {
				b.Pos = min(b.lineEnd(b.Pos), b.Pos+1)
			}

			b.Insert(strings.Repeat(string(r), n))
			b.Pos--
			b.clamp()
		}
	case "u":
		for range n {
			b.restore(false)
		}
	case "J":
		for range max(1, n-1) {
			p := b.lineEnd(b.Pos)
			if p == len(b.Text) {
				break
			}
			next, space := b.firstWord(p+1), []rune(" ")
			if p == b.lineStart(p) || category(b.Text[p-1]) == 0 || next == b.lineEnd(next) || b.Text[next] == ')' {
				space = nil
			}
			b.save()
			b.Text = slices.Replace(b.Text, p, next, space...)
			b.Pos = p
		}
		b.clamp()
	case "~":
		if end := min(b.lineEnd(b.Pos), b.Pos+n); b.Pos < end {
			b.save()
			for ; b.Pos < end; b.Pos++ {
				if r := b.Text[b.Pos]; unicode.IsUpper(r) {
					b.Text[b.Pos] = unicode.ToLower(r)
				} else {
					b.Text[b.Pos] = unicode.ToUpper(r)
				}
			}
			b.clamp()
		}
	case "/":
		b.searchFor("")
	case "n":
		b.find(b.backward)
	case "N":
		b.find(!b.backward)
	case "*", "#":
		b.findWord(key == "#", n)
	default:
		b.motion(key, n)
	}

	switch key {
	case "i", "a", "I", "A", "o", "O":
		b.times, b.typedFrom, b.opened = n, b.Pos, key == "o" || key == "O"
	}
}

// apply applies a yank, delete or change to a rune range and updates mode and register state.
func (b *Buffer) apply(op string, a, z int, line bool) {
	if op == ">" || op == "<" {
		b.shift(op, a, max(a, z-1), 1)
		return
	}
	b.vertical = false

	if op == "y" {
		b.Yanked, b.Linewise = true, line
		b.YankStart, b.YankEnd = max(0, a), min(z, len(b.Text))
		b.Register = append([]rune(nil), b.Text[b.YankStart:b.YankEnd]...)
		b.Pos = a
		b.Mode = "normal"
		b.clamp()
		return
	}

	b.Mode = "normal"
	if op == "c" {
		b.Mode = "insert"
	}
	b.cut(a, z, line)
}
