package vim

import (
	"strings"
	"testing"
)

func TestOperatorCharacterFindsAndLineYank(t *testing.T) {
	for _, tt := range []struct{ keys, text, register string }{
		{"Y", "call(a, bee) end\nnext", "call(a, bee) end\n"},
		{"ye", "call(a, bee) end\nnext", "call"},
		{"yf,", "call(a, bee) end\nnext", "call(a,"},
		{"yf(", "call(a, bee) end\nnext", "call("},
		{"df(", "a, bee) end\nnext", "call("},
		{"dfe", "e) end\nnext", "call(a, be"},
		{"de", "(a, bee) end\nnext", "call"},
		{"D", "\nnext", "call(a, bee) end"},
		{"dd", "next", "call(a, bee) end\n"},
		{"dfz", "call(a, bee) end\nnext", ""},
		{"2yfe", "call(a, bee) end\nnext", "call(a, bee"},
	} {
		t.Run(tt.keys, func(t *testing.T) {
			b := New()
			b.Text = []rune("call(a, bee) end\nnext")
			b.Mode = "normal"

			for _, r := range tt.keys {
				b.Key(string(r), string(r))
			}

			if b.String() != tt.text || string(b.Register) != tt.register {
				t.Fatalf("text %q register %q", b.String(), string(b.Register))
			}
		})
	}
}

func TestCompoundOperatorCountsMultiplyAndReset(t *testing.T) {
	for _, tt := range []struct{ sequence, text, register string }{
		{"2d3w", "seven eight", "one two three four five six "},
		{"2y3w", "one two three four five six seven eight", "one two three four five six "},
		{"2c3w", " seven eight", "one two three four five six"},
		{"2y2fe", "one two three four five six seven eight", "one two three four five"},
	} {
		t.Run(tt.sequence, func(t *testing.T) {
			b := normal("one two three four five six seven eight")
			for _, r := range tt.sequence {
				b.Key(string(r), string(r))
			}
			if b.String() != tt.text || string(b.Register) != tt.register {
				t.Fatalf("text %q, register %q", b.String(), string(b.Register))
			}
			if b.Count != "" || b.OperatorCount != "" || b.Pending != "" {
				t.Fatal("completed operator retained count state")
			}
		})
	}

	b := normal("one two three")
	keys(b, "2", "d", "3", "esc", "d", "w")
	if b.String() != "two three" {
		t.Fatal("cancelled operator count affected the next edit")
	}
	b.Set("one two three")
	b.Mode, b.Pos = "normal", 0
	keys(b, "2", "d", "3")
	b.Set("replacement")
	if b.Count != "" || b.OperatorCount != "" || b.Pending != "" {
		t.Fatal("replacement retained a pending operator")
	}
}

func TestWordOperatorsIncludeTheEndOfBuffer(t *testing.T) {
	for _, tt := range []struct{ sequence, text, register string }{
		{"dw", "", "last"}, {"dW", "", "last"},
		{"yw", "last", "last"}, {"2d3w", "", "last"},
	} {
		t.Run(tt.sequence, func(t *testing.T) {
			b := normal("last")
			for _, r := range tt.sequence {
				b.Key(string(r), string(r))
			}
			if b.String() != tt.text || string(b.Register) != tt.register {
				t.Fatalf("text %q, register %q", b.String(), string(b.Register))
			}
		})
	}
}

// TestLinesAreDeletedAndPutBackWhole deletes any line with dd, the last and an empty one too, keeps a line that
// cc empties, and puts whole lines back below or above the cursor.
func TestLinesAreDeletedAndPutBackWhole(t *testing.T) {
	for _, tt := range []struct {
		name, from string
		at         int
		keys, text string
		register   string
		pos        int
	}{
		{"an empty last line", "one\n", 4, "dd", "one", "\n", 0},
		{"empty lines at the end, one by one", "one\n\n\n", 6, "dddd", "one\n", "\n", 4},
		{"an empty line in the middle", "one\n\ntwo", 4, "dd", "one\ntwo", "\n", 4},
		{"two empty lines at once", "one\n\n\ntwo", 4, "2dd", "one\ntwo", "\n\n", 4},
		{"the last line", "one\ntwo", 5, "dd", "one", "two\n", 0},
		{"the only line", "one", 1, "dd", "", "one\n", 0},
		{"the only line, empty", "", 0, "dd", "", "\n", 0},
		{"the last line, put back above", "one\ntwo", 5, "ddP", "two\none", "two\n", 0},
		{"the last line, put back below", "one\ntwo", 5, "ddp", "one\ntwo", "two\n", 4},
		{"the last line yanked and put above the first", "one\ntwo", 5, "yyggP", "two\none\ntwo", "two\n", 0},
		{"a line yanked and put below twice", "one\ntwo", 0, "yy2p", "one\none\none\ntwo", "one\n", 4},
		{"a line changed keeps its place", "one\ntwo\nthree", 5, "cc", "one\n\nthree", "two", 4},
		{"the last line selected whole", "one\ntwo", 5, "Vd", "one", "two\n", 0},
		{"an empty last line selected whole", "one\n", 4, "Vd", "one", "\n", 0},
		{"the last line yanked with Y", "one\ntwo", 5, "Y", "one\ntwo", "two\n", 5},
	} {
		t.Run(tt.name, func(t *testing.T) {
			b := New()
			b.Text, b.Pos, b.Mode = []rune(tt.from), tt.at, "normal"
			for _, r := range tt.keys {
				b.Key(string(r), string(r))
			}
			if b.String() != tt.text || string(b.Register) != tt.register || b.Pos != tt.pos {
				t.Fatalf("text %q register %q at %d", b.String(), string(b.Register), b.Pos)
			}
		})
	}
}

// TestOperatorsOnLinesPairsAndBackwardFinds cover what vim covers, and nothing for a motion that leads nowhere.
func TestOperatorsOnLinesPairsAndBackwardFinds(t *testing.T) {
	for _, tt := range []struct {
		name, from string
		at         int
		keys, text string
		register   string
		line       bool
		pos        int
	}{
		{"to the first line", "one\ntwo\nthree", 5, "dgg", "three", "one\ntwo\n", true, 0},
		{"to a line", "one\ntwo\nthree\nfour", 15, "d2gg", "one", "two\nthree\nfour\n", true, 0},
		{"to a line with G", "one\ntwo\nthree\nfour", 10, "d2G", "one\nfour", "two\nthree\n", true, 4},
		{"to a line after a counted G", "one\ntwo\nthree", 9, "2Gdd", "one\nthree", "two\n", true, 4},
		{"to the last line", "one\ntwo\nthree", 5, "dG", "one", "two\nthree\n", true, 0},
		{"down", "one\ntwo\nthree", 1, "dj", "three", "one\ntwo\n", true, 0},
		{"down by a count", "one\ntwo\nthree\nfour", 1, "d2j", "four", "one\ntwo\nthree\n", true, 0},
		{"up", "one\ntwo\nthree", 5, "dk", "three", "one\ntwo\n", true, 0},
		{"down from the last line", "one\ntwo", 5, "dj", "one\ntwo", "kept", false, 5},
		{"up from the first line", "one\ntwo", 1, "dk", "one\ntwo", "kept", false, 1},
		{"lines changed", "one\ntwo\nthree", 1, "cj", "\nthree", "one\ntwo", true, 0},
		{"lines yanked upward", "one\ntwo\nthree", 5, "yk", "one\ntwo\nthree", "one\ntwo\n", true, 1},
		{"lines yanked downward", "one\ntwo\nthree", 5, "yj", "one\ntwo\nthree", "two\nthree\n", true, 5},
		{"pair", "a(b)c", 1, "d%", "ac", "(b)", false, 1},
		{"pair backward", "a(b)c", 3, "d%", "ac", "(b)", false, 1},
		{"no pair", "abc", 1, "d%", "abc", "kept", false, 1},
		{"back to a character", "a,b,c", 4, "dF,", "a,bc", ",", false, 3},
		{"back to an earlier character", "a,b,c", 4, "2dF,", "ac", ",b,", false, 1},
		{"back till a character", "a,bcd", 4, "dT,", "a,d", "bc", false, 2},
		{"back till the next character", "a,b", 2, "dT,", "a,b", "kept", false, 2},
		{"forward to the character beside", "a,b", 0, "dt,", ",b", "a", false, 0},
		{"the last word of a line", "one two\nthree", 4, "dw", "one \nthree", "two", false, 3},
		{"the blank end of a line", "one  \nthree", 3, "dw", "one\nthree", "  ", false, 2},
		{"an empty line as a word", "one\n\n  two", 4, "dw", "one\n  two", "\n", false, 4},
		{"the last character", "one\ntwo", 2, "dl", "on\ntwo", "e", false, 1},
		{"more characters than there are", "one\ntwo", 1, "d5l", "o\ntwo", "ne", false, 0},
		{"the rest of an empty line", "one\n\ntwo", 4, "d$", "one\n\ntwo", "kept", false, 4},
		{"lines with an empty last one", "one\ntwo\n", 5, "dG", "one", "two\n", true, 0},
		{"changed on an empty line", "one\n\ntwo", 4, "cw", "one\n\ntwo", "kept", false, 4},
		{"no such character", "abc", 1, "cfz", "abc", "kept", false, 1},
		{"a word at its end", "one two", 2, "cw", "on two", "e", false, 2},
		{"a word at its end and the next", "one two x", 2, "c2w", "on x", "e two", false, 2},
		{"back over a break", "one two\nthree", 8, "db", "one \nthree", "two", false, 3},
		{"to the paragraph's end", "one two\nthree\n\nx", 2, "d}", "on\n\nx", "e two\nthree", false, 1},
		{"to the paragraph's end, changed", "one\ntwo\n\nx", 1, "c}", "o\n\nx", "ne\ntwo", false, 1},
		{"a paragraph from its first word", "one\n  two\n\nx", 6, "d}", "one\n\nx", "  two\n", true, 4},
		{"a paragraph yanked", "one\n  two\n\nx", 5, "y}", "one\n  two\n\nx", "  two\n", true, 5},
		{"to a match", "one two\nthree", 1, "d/thr[enter]", "o\nthree", "ne two", false, 0},
		{"to a match before", "one two", 4, "c/one[enter]", "two", "one ", false, 0},
		{"to no match", "one dw", 0, "d/dwx[enter]", "one dw", "kept", false, 0},
		{"unknown", "abc", 1, "dz", "abc", "kept", false, 1},
		{"unknown after a count", "abc", 1, "d2z", "abc", "kept", false, 1},
		{"nothing before", "abc", 0, "dh", "abc", "kept", false, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			b := New()
			b.Text, b.Pos, b.Mode, b.Register = []rune(tt.from), tt.at, "normal", []rune("kept")
			b.input(typed(tt.keys)...)
			if b.String() != tt.text || string(b.Register) != tt.register || b.Linewise != tt.line || b.Pos != tt.pos {
				t.Fatalf("text %q register %q lines %t at %d", b.String(), string(b.Register), b.Linewise, b.Pos)
			}
			if typing := b.Mode == "insert"; typing != (tt.keys[0] == 'c' && tt.keys != "cfz") {
				t.Fatalf("left in %s mode", b.Mode)
			}
			if b.Pending != "" || b.Count != "" || b.OperatorCount != "" {
				t.Fatalf("keys left over: %q %q %q", b.OperatorCount, b.Pending, b.Count)
			}
		})
	}
}

// TestKeysOnASelection change it as one step of undo and end it. p swaps it with the register, P keeps the register.
func TestKeysOnASelection(t *testing.T) {
	const text = "one two\nthree\nfour"
	for _, tt := range []struct {
		keys, want string
		pos        int
		register   string
	}{
		{"wviwsx[esc]", "one x\nthree\nfour", 4, "two"},
		{"wviwohd", "one\nthree\nfour", 2, " two"},
		{"wviw~", "one TWO\nthree\nfour", 4, "kept"},
		{"lVj~", "ONE TWO\nTHREE\nfour", 0, "kept"},
		{"yiwwviw2p", "one oneone\nthree\nfour", 9, "two"},
		{"yiwwviwP", "one one\nthree\nfour", 6, "one"},
		{"yiwjVp", "one two\none\nfour", 8, "three"},
		{"yyGVp", "one two\nthree\none two", 14, "four"},
		{"yyjviwp", "one two\n\none two\n\nfour", 9, "three"},
	} {
		b := normal(text)
		b.Register = []rune("kept")
		b.input(typed(tt.keys)...)
		if b.String() != tt.want || b.Pos != tt.pos || string(b.Register) != tt.register || b.Mode != "normal" {
			t.Errorf("%s: %q at %d in %s, register %q", tt.keys, b.String(), b.Pos, b.Mode, string(b.Register))
		}
		if b.input("u"); b.String() != text {
			t.Errorf("%s is not undone at once: %q", tt.keys, b.String())
		}
	}
}

// TestJoinedLinesAreOneSpaceApart, without one before a bracket, after a blank and for an empty line.
func TestJoinedLinesAreOneSpaceApart(t *testing.T) {
	for _, tt := range []struct {
		from, keys, want string
		pos              int
	}{
		{"f(a,\n    b\n  )", "3J", "f(a, b)", 6},
		{"one \n\ttwo", "J", "one two", 4},
		{"one\n  \ntwo", "J", "one\ntwo", 2},
		{"\n  two", "J", "two", 0},
		{"one\ntwo", "9J", "one two", 3},
	} {
		b := normal(tt.from)
		if b.input(typed(tt.keys)...); b.String() != tt.want || b.Pos != tt.pos {
			t.Errorf("%s of %q: %q at %d", tt.keys, tt.from, b.String(), b.Pos)
		}
		if b.input("u"); b.String() != tt.from {
			t.Errorf("undo left %q of %q", b.String(), tt.from)
		}
	}
}

// TestBackspaceLeavesTheRegister with what was yanked before typing.
func TestBackspaceLeavesTheRegister(t *testing.T) {
	b := normal("one two")
	b.input("y", "w", "A", "x", "backspace", "esc", "p")
	if b.String() != "one twoone " {
		t.Fatalf("pasted %q", b.String())
	}
}

// TestVisualLettersOfTextObjectsDoNotInsert anything into the text.
func TestVisualLettersOfTextObjectsDoNotInsert(t *testing.T) {
	for _, key := range []string{"i", "a"} {
		b := normal("one two")
		b.input("v", key, "z")
		if b.Mode != "visual" || b.String() != "one two" || b.Pending != "" {
			t.Fatalf("%s left %s with %q pending and %q", key, b.Mode, b.Pending, b.String())
		}
	}
}

// TestLinesAreIndentedByFourSpaces and back, as one step of undo. empty lines stay empty.
func TestLinesAreIndentedByFourSpaces(t *testing.T) {
	const text = "one\n\n  two\n\tthree"
	for _, tt := range []struct {
		at         int
		keys, want string
		pos        int
	}{
		{1, ">>", "    one\n\n  two\n\tthree", 4},
		{0, "3>>", "    one\n\n      two\n\tthree", 4},
		{5, "<<", "one\n\ntwo\n\tthree", 5},
		{5, "2<<", "one\n\ntwo\nthree", 5},
		{0, "<<", text, 0},
		{5, ">j", "one\n\n      two\n    \tthree", 11},
		{5, ">gg", "    one\n\n      two\n\tthree", 4},
		{0, ">}", "    one\n\n  two\n\tthree", 4},
		{5, ">ip", "one\n\n      two\n    \tthree", 11},
		{0, ">z", text, 0},
		{0, "Vjj>", "    one\n\n      two\n\tthree", 4},
		{0, "v2>", "        one\n\n  two\n\tthree", 8},
		{5, "Vj<", "one\n\ntwo\nthree", 5},
	} {
		b := normal(text)
		b.Pos, b.Register = tt.at, []rune("kept")
		b.input(strings.Split(tt.keys, "")...)
		if b.String() != tt.want || b.Pos != tt.pos || b.Mode != "normal" || string(b.Register) != "kept" {
			t.Errorf("%s at %d: %q at %d in %s", tt.keys, tt.at, b.String(), b.Pos, b.Mode)
		}
		if b.String() != text {
			if b.input("u"); b.String() != text {
				t.Errorf("%s is not undone at once: %q", tt.keys, b.String())
			}
		}
	}
}
