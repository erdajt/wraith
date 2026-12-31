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

// change is what . repeats: its keys, with those of a selection it began with but without the count of an operator.
type change struct {
	presses []press
	count   int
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

// record keeps a key of what may become a change. it begins with the first key in normal mode, and ends where something
// else than a key put the editor into another state.
func (b *Buffer) record(key, text string) {
	if b.Mode == "normal" && b.counting(key) {
		return
	}
	typing := b.Mode == "insert"
	if b.Mode == "normal" && b.Pending == "" {
		b.recording, b.edited = true, false
		b.recorded = change{presses: b.recorded.presses[:0]}
	} else if b.recording = b.recording && b.left == [2]string{b.Mode, b.Pending}; !b.recording {
		return
	}

	c := &b.recorded
	if b.Mode == "normal" {
		c.count = b.counted()
	} else if typing && inserts(key, text) {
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
	b.endStep()
	if b.recording && b.missed && b.Mode != "normal" {
		// a selection takes nothing from the two keys of what was not found
		b.recorded.presses = b.recorded.presses[:len(b.recorded.presses)-2]
	}
	if b.Mode != "normal" || b.Pending != "" {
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
	if b.failed = len(c.presses) == 0; b.failed {
		return
	}
	if c.count > 1 {
		b.Count = strconv.Itoa(c.count)
	}
	b.repeating = true
	for _, p := range c.presses {
		// a change that finds nothing here must not run what follows as commands
		if p.typing != (b.Mode == "insert") {
			break
		}
		if b.press(p.key, string(p.text)); b.missed {
			break
		}
	}
	if b.Mode != "normal" || b.Pending != "" {
		b.press("esc", "")
	}
	b.Count, b.OperatorCount = "", ""
	b.repeating, b.recording = false, false
	b.settle()
}

// again writes what was typed after a count and i, a, I, A, o or O as often as the count says, and what was typed on
// the first line of a block on the others.
func (b *Buffer) again() {
	if b.times > 0 && b.typedFrom <= b.Pos {
		text := string(b.Text[b.typedFrom:b.Pos])
		if b.opened {
			text = "\n" + text
		}
		if b.times > 1 {
			b.Insert(strings.Repeat(text, b.times-1))
		}
		if text != "" && !strings.Contains(text, "\n") {
			b.typeUnder(strings.Repeat(text, b.times))
		}
	}
	b.times, b.under = 0, column{}
}
