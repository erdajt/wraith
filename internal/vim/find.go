package vim

import "strings"

// Find is a character search that ; and , repeat.
type Find struct {
	Motion string
	Target rune
}

// findPending reports whether a character-search motion is waiting for its target.
func (b *Buffer) findPending() bool {
	p := b.Pending
	return len(p) > 0 && len(p) <= 2 && strings.Contains("fFtT", p[len(p)-1:])
}

// findCharacter moves to the counted target on the current line, applying inclusive or till motion.
func (b *Buffer) findCharacter(motion string, target rune, count int) bool {
	step := 1
	if motion == "F" || motion == "T" {
		step = -1
	}

	start, end := b.lineStart(b.Pos), b.lineEnd(b.Pos)
	for i := b.Pos + step; i >= start && i < end; i += step {
		if b.Text[i] != target {
			continue
		}

		count--
		if count != 0 {
			continue
		}

		b.Pos = i
		if motion == "t" || motion == "T" {
			b.Pos -= step
		}
		return true
	}

	return false
}

// findAgain repeats the last character search, back in the other direction. one that stops before a character goes on
// to the next when it stands there already.
func (b *Buffer) findAgain(back bool, n int) {
	motion, start := b.LastFind.Motion, b.Pos
	if back {
		motion = map[string]string{"f": "F", "F": "f", "t": "T", "T": "t"}[motion]
	}
	if motion == "" {
		return
	}

	beside := 0
	if motion == "t" {
		beside = 1
	} else if motion == "T" {
		beside = -1
	}
	if at := start + beside; n == 1 && at >= 0 && at < len(b.Text) && b.Text[at] == b.LastFind.Target {
		b.Pos = at
	}
	if !b.findCharacter(motion, b.LastFind.Target, n) {
		b.Pos, b.failed = start, true
	}
}
