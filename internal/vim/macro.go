package vim

import (
	"maps"
	"slices"
	"strings"
	"time"
)

// what one replay may do at most, with all macros it calls: one that calls itself may never come to a key that fails.
// work is the length of the text at each key, as a key can look at all of it.
const (
	maxMacroKeys = 100_000
	maxMacroText = 1 << 20
	maxMacroWork = 1 << 28
	maxMacroTime = time.Second
)

// Macros are keys kept under a letter, for all buffers.
type Macros struct {
	kept         map[string][]macroKey
	letter, last string
	recorded     []macroKey

	keys, work int
	began      time.Time
	stopped    bool
	copied     []rune
}

// macroKey is a key as it was typed, with the count it had, which a key that turns pages sets itself.
type macroKey struct {
	key, text, count string
	typing           bool
	on               *Buffer
}

// Recording is the letter of the macro that is being recorded, or nothing.
func (m *Macros) Recording() string { return m.letter }

// Stop ends the recording and reports whether there was one.
func (m *Macros) Stop() bool {
	if m.letter == "" {
		return false
	}
	if m.kept == nil {
		m.kept = map[string][]macroKey{}
	}
	m.kept[m.letter] = m.recorded
	m.letter, m.recorded = "", nil
	return true
}

// Forget drops the keys typed so far in the recording, which goes on, and the macros that were typed in a buffer.
func (m *Macros) Forget(b *Buffer) {
	m.recorded = nil
	maps.DeleteFunc(m.kept, func(_ string, keys []macroKey) bool {
		return slices.ContainsFunc(keys, func(k macroKey) bool { return k.on == b })
	})
}

// Key applies a key to a buffer. what follows Q and a letter is recorded until q or Q, and @ and the letter types it
// again in one step of undo.
func (m *Macros) Key(b *Buffer, key, text string) {
	commands := takesCommands(b)
	b.Yanked, b.Notice = false, ""
	switch {
	case commands && b.Pending == "" && (key == "q" || key == "Q") && m.Stop():
		b.Count = ""
		return
	case commands && b.Pending == "" && key == "Q":
		b.Pending, b.Count = key, ""
		return
	case commands && b.Pending == "Q":
		if b.Pending = ""; isLetter(key) {
			m.letter = key
		}
		return
	}

	if m.letter != "" {
		m.recorded = append(m.recorded, macroKey{key, text, b.Count, b.Mode == "insert", b})
	}
	if !commands || b.Pending != "@" {
		m.press(b, key, text)
		return
	}
	m.keys, m.work, m.began, m.stopped, m.copied = 0, 0, time.Now(), false, nil
	b.replaying = true
	m.press(b, key, text)
	b.replaying = false
	if b.Mode != "insert" {
		b.endStep()
	}
	b.Yanked = m.copied != nil && slices.Equal(m.copied, b.Register)
	if m.stopped {
		b.Notice = "the macro was stopped before its end: it went on for too long"
	}
}

// press applies one key, typed or of a macro.
func (m *Macros) press(b *Buffer, key, text string) {
	switch {
	case takesCommands(b) && b.Pending == "" && key == "@":
		b.Pending = key
	case takesCommands(b) && b.Pending == "@":
		n := b.counted()
		b.Pending, b.Count, b.OperatorCount = "", "", ""
		if key == "@" {
			key = m.last
		}
		m.play(b, key, n)
	default:
		b.Key(key, text)
		if b.Yanked {
			m.copied = b.Register
		}
	}
}

// play types a macro n times, up to a key that fails.
func (m *Macros) play(b *Buffer, letter string, n int) {
	keys, kept := m.kept[letter]
	if b.failed = !kept; b.failed {
		if isLetter(letter) {
			b.Notice = "there is no macro " + letter
		}
		return
	}

	m.last = letter
	for range n {
		m.keys++
		for _, k := range keys {
			m.keys, m.work = m.keys+1, m.work+len(b.Text)
			m.stopped = m.stopped || m.exhausted(b)
			// typed text must not run as commands where the keys before it did something else
			if m.stopped || k.typing != (b.Mode == "insert") {
				b.failed = true
				return
			}
			b.Count = k.count
			if m.press(b, k.key, k.text); b.failed {
				return
			}
		}
	}
}

func (m *Macros) exhausted(b *Buffer) bool {
	return m.keys > maxMacroKeys || m.work > maxMacroWork || len(b.Text) > maxMacroText || time.Since(m.began) > maxMacroTime
}

func isLetter(key string) bool { return len(key) == 1 && key >= "a" && key <= "z" }

// takesCommands reports whether the keys of a buffer are commands, not text or a search.
func takesCommands(b *Buffer) bool {
	return b.Mode == "normal" || strings.HasPrefix(b.Mode, "visual")
}
