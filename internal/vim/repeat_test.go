package vim

import (
	"strings"
	"testing"
)

const lines = "one two (three)\nfour (five) six\nseven eight\nnine ten\neleven"

// typed splits what is typed into keys. brackets hold the name of a key.
func typed(s string) []string {
	var out []string
	for s != "" {
		if name, rest, ok := strings.Cut(s[1:], "]"); s[0] == '[' && ok {
			out, s = append(out, name), rest
			continue
		}
		r := []rune(s)[0]
		out, s = append(out, string(r)), s[len(string(r)):]
	}
	return out
}

// TestDotRepeatsTheLastChange with its text, once or as often as a new count says, and undoes it in one step.
func TestDotRepeatsTheLastChange(t *testing.T) {
	for _, tt := range []struct {
		name, first, again string
		want               string
	}{
		{"character", "x", ".", "e two (three)"},
		{"character with a count", "2x", ".", "two (three)"},
		{"character with another count", "2x", "3.", "wo (three)"},
		{"word", "dw", "2.", "three)\n"},
		{"word with counts on both sides", "2d1w", ".", ")\n"},
		{"line", "dd", ".", "seven eight"},
		{"line with a count", "dd", "3.", "eleven"},
		{"changed word", "ciwnew[esc]", "w.", "new new (three)"},
		{"changed word with a correction", "ciwnex[backspace]w[esc]", "w.", "new new (three)"},
		{"changed brackets", "f(ci(x[esc]", "j0f(.", "one two (x)\nfour (x) six"},
		{"changed line", "ccx[esc]", "j.", "x\nx\nseven"},
		{"rest of the line", "wD", "j0w.", "one \nfour \nseven"},
		{"replaced character", "r0", "l.", "00e two"},
		{"replaced characters", "r0", "l2.", "000 two"},
		{"a digit is no count", "r2", "l.", "22e two"},
		{"case", "~", "..", "ONE two"},
		{"case with a count", "~", "2.", "ONE two"},
		{"joined lines", "J", ".", "one two (three) four (five) six seven eight\n"},
		{"joined lines with a count", "J", "3.", "one two (three) four (five) six seven eight nine ten\n"},
		{"opened line", "ox[esc]", ".", "one two (three)\nx\nx\nfour"},
		{"opened line with a count", "Ox[esc]", "2.", "x\nx\nx\none"},
		{"appended text", "A, a[esc]", "j.", "one two (three), a\nfour (five) six, a\n"},
		{"appended text with a count", "A![esc]", "j3.", "one two (three)!\nfour (five) six!!!\n"},
		{"appended lines", "A[enter]x[esc]", ".", "one two (three)\nx\nx\nfour"},
		{"indented lines", ">>", "j.", "    one two (three)\n    four (five) six\nseven"},
		{"indented lines with a count", ">>", "2.", "        one two (three)\n    four (five) six\nseven"},
		{"pasted text", "yep", ".", "ooneonene two"},
		{"pasted lines", "yyjp", ".", "one two (three)\nfour (five) six\none two (three)\none two (three)\nseven"},
		{"search", "d/t[enter]", ".", "three)"},
		{"find", "dfe", ".", "e)\n"},
		{"selected characters", "vld", ".", "two (three)"},
		{"selected characters changed", "vlcxy[esc]", "w.", "xye xyo (three)"},
		{"selected word", "viwd", ".", "two (three)"},
		{"selected characters after a find of nothing", "vfzld", ".", "two (three)"},
		{"selected lines", "Vjd", ".", "eleven"},
		{"selected lines indented", "Vj2>", "2j.",
			"        one two (three)\n        four (five) six\n        seven eight\n        nine"},
		{"after a motion, a yank and an undo", "xwyiwu", ".", "ne two"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			b := normal(lines)
			b.input(typed(tt.first + tt.again[:len(tt.again)-1])...)
			before := b.String()
			b.input(".")
			if !strings.HasPrefix(b.String(), tt.want) || b.Mode != "normal" || b.Pending+b.Count != "" {
				t.Fatalf("%q in %s with %q%q left", b.String(), b.Mode, b.Count, b.Pending)
			}
			if b.input("u"); b.String() != before {
				t.Fatalf("undo left %q, want %q", b.String(), before)
			}
		})
	}
}

// TestDotForgetsWhatDidNotComeFromKeys and never runs typed text as commands.
func TestDotForgetsWhatDidNotComeFromKeys(t *testing.T) {
	for name, change := range map[string]func(b *Buffer){
		"set":    func(b *Buffer) { b.Set("other text") },
		"sync":   func(b *Buffer) { b.SyncText("other text", true) },
		"splice": func(b *Buffer) { b.Splice(0, []rune("other text")) },
		"added":  func(b *Buffer) { b.Splice(len(b.Text), []rune(" more")) },
	} {
		b := normal("some text here")
		b.input(typed("xA!")...)
		change(b)
		b.input(typed("?[esc]0")...)
		before := b.String()
		if b.input("."); b.String() != before[1:] {
			t.Errorf("%s: %q became %q", name, before, b.String())
		}
	}

	b := normal("a (b) c\nplain")
	b.input(typed("f(ci(dd[esc]j.")...)
	if b.String() != "a (dd) c\nplain" || b.Mode != "normal" {
		t.Fatalf("a change without its brackets left %q in %s", b.String(), b.Mode)
	}
	if b.input("k", "0", "f", "d", "."); b.String() != "a (dd) c\nplain" || b.Pos != 4 {
		t.Fatalf("the change was lost: %q at %d", b.String(), b.Pos)
	}

	b = normal("a,b\nplain")
	b.input(typed("vf,dj.")...)
	if b.String() != "b\nplain" || b.Mode != "normal" {
		t.Fatalf("a selection without its character left %q in %s", b.String(), b.Mode)
	}

	b = normal("abc")
	b.input(".", "3", ".")
	if b.String() != "abc" || b.Count != "" {
		t.Fatalf("no change was repeated as %q", b.String())
	}
}

// TestCountsBeforeTypingWriteTheTextAsOften, as one step, unless the cursor moves meanwhile.
func TestCountsBeforeTypingWriteTheTextAsOften(t *testing.T) {
	for keys, want := range map[string]string{
		"3iab[esc]": "abababone\ntwo", "2A, x[esc]": "one, x, x\ntwo", "3ox[esc]": "one\nx\nx\nx\ntwo",
		"2Ox[enter]y[esc]": "x\ny\nx\ny\none\ntwo",
		"3iab[left]c[esc]": "acbone\ntwo", "3i[esc]": "one\ntwo", "3~": "ONE\ntwo", "9rz": "one\ntwo",
	} {
		b := normal("one\ntwo")
		b.input(typed(keys)...)
		if b.String() != want || b.Mode != "normal" {
			t.Errorf("%s: %q in %s", keys, b.String(), b.Mode)
		}
	}
}
