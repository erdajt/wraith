package vim

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Key applies one key. everything typed in insert mode is one step of undo with the change that began it.
func (b *Buffer) Key(key, text string) {
	b.press(key, text)
	if b.Mode != "insert" {
		b.step = 0
	}
}

// press dispatches a key according to the current mode, count and pending operator.
func (b *Buffer) press(key, text string) {
	b.Yanked = false
	vertical := key == "up" || key == "down" || b.Mode != "insert" && (key == "j" || key == "k")
	count := b.Mode != "insert" && key >= "0" && key <= "9" && (key != "0" || b.Count != "")
	if b.Mode == "search" || b.Pending != "" || !vertical && !count {
		b.vertical = false
	}

	if key == "esc" {
		if b.Mode == "insert" && b.Pos > b.lineStart(b.Pos) {
			b.Pos--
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
			b.find(false)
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
			b.step = 0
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

	n, _ := strconv.Atoi(b.Count)
	operatorCount, _ := strconv.Atoi(b.OperatorCount)
	n = min(9999, max(1, n)*max(1, operatorCount))
	if b.Pending == "r" || b.findPending() {
		b.pendingKey(key, text, n)
		if b.Pending == "" {
			b.Count, b.OperatorCount = "", ""
		}
		return
	}

	if key >= "0" && key <= "9" && (key != "0" || b.Count != "") {
		if len(b.Count) < 4 {
			b.Count += key
		}
		return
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
		b.Pos = b.lineStart(b.Pos)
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
				lines := strings.Repeat(string(r), n)
				if key == "p" {
					b.Pos = b.lineEnd(b.Pos)
					if b.Pos < len(b.Text) {
						b.Pos++
					} else {
						lines = "\n" + strings.TrimSuffix(lines, "\n")
					}
				} else {
					b.Pos = b.lineStart(b.Pos)
				}
				at := b.Pos
				b.Insert(lines)
				b.Pos = at
				if strings.HasPrefix(lines, "\n") {
					b.Pos++
				}
				b.clamp()
				break
			}
			if key == "p" {
				b.Pos = min(len(b.Text), b.Pos+1)
			}

			b.Insert(strings.Repeat(string(r), n))
			b.clamp()
		}
	case "u":
		for range n {
			b.restore(false)
		}
	case "J":
		p := b.lineEnd(b.Pos)
		if p < len(b.Text) {
			b.save()
			b.Text[p] = ' '
		}
	case "~":
		if b.Pos < len(b.Text) {
			b.save()
			r := b.Text[b.Pos]
			if unicode.IsUpper(r) {
				b.Text[b.Pos] = unicode.ToLower(r)
			} else {
				b.Text[b.Pos] = unicode.ToUpper(r)
			}

			b.Pos++
			b.clamp()
		}
	case "/":
		b.Mode = "search"
		b.query = ""
	case "n":
		b.find(b.backward)
	case "N":
		b.find(!b.backward)
	case "*", "#":
		b.findWord(key == "#", n)
	default:
		b.motion(key, n)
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
