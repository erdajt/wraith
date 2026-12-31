package vim

import (
	"strconv"
	"strings"
)

// press is one key of a change. all that is typed between two other keys is one press without a name.
type press struct {
	key    string
	text   []byte
	typing bool
}

// change is what . repeats: its keys without the digits of a count, and the size of the selection it began with.
type change struct {
	presses        []press
	count          int
	visual         string
	lines, columns int
}

// counting reports whether a digit belongs to a count.
func (b *Buffer) counting(key string) bool {
	return key >= "0" && key <= "9" && (key != "0" || b.Count != "") &&
		b.Mode != "insert" && b.Mode != "search" && b.Pending != "r" && !b.findPending()
}

// counted is the count typed so far, before an operator and after it.
func (b *Buffer) counted() int {
	n, _ := strconv.Atoi(b.Count)
	operator, _ := strconv.Atoi(b.OperatorCount)
	return min(9999, max(1, n)*max(1, operator))
}

// inserts reports whether a key writes its text while typing.
func inserts(key, text string) bool {
	switch key {
	case "esc", "backspace", "delete", "enter", "tab", "left", "right", "up", "down", "home", "end":
		return false
	}
	return text != ""
}

// record keeps a key of what may become a change. it begins with the first key in normal or visual mode, and ends where
// something else than a key put the editor into another state.
func (b *Buffer) record(key, text string) {
	if b.counting(key) {
		return
	}
	typing := b.Mode == "insert"
	if !typing && b.Mode != "search" && b.Pending == "" {
		b.recording, b.edited = true, false
		b.recorded = change{presses: b.recorded.presses[:0]}
		if b.Mode != "normal" && len(key) == 1 && strings.Contains("dcxX><", key) {
			b.recorded.visual = b.Mode
			first, last := min(b.Anchor, b.Pos), max(b.Anchor, b.Pos)
			b.recorded.columns = last - max(first, b.lineStart(last)) + 1
			for _, r := range b.Text[first:last] {
				if r == '\n' {
					b.recorded.lines++
				}
			}
		}
	} else if b.recording = b.recording && b.left == [2]string{b.Mode, b.Pending}; !b.recording {
		return
	}

	c := &b.recorded
	if !typing {
		c.count = b.counted()
	} else if inserts(key, text) {
		key = ""
		if last := &c.presses[len(c.presses)-1]; last.key == "" {
			last.text = append(last.text, text...)
			return
		}
	}
	c.presses = append(c.presses, press{key, []byte(text), typing})
}

// settle ends what a key finished: the step of undo, and the change that . repeats from now on.
func (b *Buffer) settle() {
	b.left = [2]string{b.Mode, b.Pending}
	if b.Mode == "insert" {
		return
	}
	b.step = 0
	if b.Mode == "search" || b.Pending != "" {
		return
	}
	if b.recording && b.edited {
		b.change, b.recorded = b.recorded, change{}
	}
	b.recording = false
}

// repeat applies the last change at the cursor as one step of undo. a count takes the place of the one it had.
func (b *Buffer) repeat() {
	if b.Count != "" {
		b.change.count = b.counted()
	}
	b.Count, b.vertical, b.Yanked = "", false, false
	c := b.change
	if len(c.presses) == 0 {
		return
	}
	if c.count > 1 {
		b.Count = strconv.Itoa(c.count)
	}
	if c.visual != "" {
		b.Mode, b.Anchor = c.visual, b.Pos
		end := b.linesOn(c.lines + 1)
		b.Pos = min(max(b.Anchor, b.lineStart(end))+c.columns-1, max(b.Anchor, b.lineStart(end), end-1))
	}

	b.repeating = true
	for _, p := range c.presses {
		// a change that finds nothing here must not run its text as commands
		if p.typing != (b.Mode == "insert") {
			break
		}
		b.press(p.key, string(p.text))
	}
	if b.Mode != "normal" || b.Pending != "" {
		b.press("esc", "")
	}
	b.Count, b.OperatorCount = "", ""
	b.repeating, b.recording = false, false
	b.settle()
}

// again writes what was typed after a count and i, a, I, A, o or O as often as the count says.
func (b *Buffer) again() {
	if b.times > 1 && b.typedFrom <= b.Pos {
		text := string(b.Text[b.typedFrom:b.Pos])
		if b.opened {
			text = "\n" + text
		}
		b.Insert(strings.Repeat(text, b.times-1))
	}
	b.times = 0
}
