package vim

import "testing"

const table = "one two three\nfour five six\nab\n\nseven eight nine"

// TestABlockIsChangedOnEachLine as nvim does it, in one step of undo, with lines that end before it left alone.
func TestABlockIsChangedOnEachLine(t *testing.T) {
	for _, tt := range []struct {
		keys, want string
		pos        int
		register   string
	}{
		{"l[ctrl+v]4jld", "o two three\nfr five six\na\n\nsen eight nine", 1, "ne\nou\nb\n\nev"},
		{"w[ctrl+v]4j$d", "one \nfour\nab\n\nseve", 3, "two three\n five six\n\n\nn eight nine"},
		{"l[ctrl+v]jly", table, 1, "ne\nou"},
		{"l[ctrl+v]4jlcXY[esc]", "oXY two three\nfXYr five six\naXY\n\nsXYen eight nine", 2, "ne\nou\nb\n\nev"},
		{"l[ctrl+v]jlCx[esc]", "ox\nfx\nab\n\nseven eight nine", 1, "ne two three\nour five six"},
		{"[ctrl+v]GI- [esc]", "- one two three\n- four five six\n- ab\n- \n- seven eight nine", 0, "kept"},
		{"lll[ctrl+v]4jIX[esc]", "oneX two three\nfouXr five six\nab\n\nsevXen eight nine", 3, "kept"},
		{"ll[ctrl+v]4jA|[esc]", "one| two three\nfou|r five six\nab |\n   |\nsev|en eight nine", 2, "kept"},
		{"$[ctrl+v]jjA;[esc]", "one two three;\nfour five six;\nab;\n\nseven eight nine", 1, "kept"},
		{"[ctrl+v]j2Iab[backspace][esc]", "aaone two three\naafour five six\nab\n\nseven eight nine", 0, "kept"},
		{"l[ctrl+v]jlr0", "o00 two three\nf00r five six\nab\n\nseven eight nine", 1, "kept"},
		{"l[ctrl+v]4jl~", "oNE two three\nfOUr five six\naB\n\nsEVen eight nine", 1, "kept"},
		{"l[ctrl+v]jl>", "o    ne two three\nf    our five six\nab\n\nseven eight nine", 1, "kept"},
		{"w[ctrl+v]jllohd", "one three\nfouve six\nab\n\nseven eight nine", 3, " two\nr fi"},
		{"w[ctrl+v]jllOld", "one t three\nfour ve six\nab\n\nseven eight nine", 5, "wo\nfi"},
		{"l[ctrl+v]jiwd", "otwo three\nf five six\nab\n\nseven eight nine", 1, "ne \nour"},
		{"vjl[ctrl+v]d", "e two three\nur five six\nab\n\nseven eight nine", 0, "on\nfo"},
		{"[ctrl+v]jlJSR[esc]", table, 15, "kept"},
		{"jjj[ctrl+v]x", table, 31, "kept"},
		{"jjj[ctrl+v]cX[esc]", "one two three\nfour five six\nab\nX\nseven eight nine", 31, "kept"},
	} {
		b := normal(table)
		b.Register = []rune("kept")
		b.input(typed(tt.keys)...)
		if b.String() != tt.want || b.Pos != tt.pos || string(b.Register) != tt.register || b.Mode != "normal" {
			t.Errorf("%s: %q at %d in %s, register %q", tt.keys, b.String(), b.Pos, b.Mode, string(b.Register))
		}
		if b.input("u"); tt.want != table && b.String() != table {
			t.Errorf("%s is not undone at once: %q", tt.keys, b.String())
		}
	}
}

// TestABlockIsPutBesideWhatIsThere, filled up with blanks where something follows it, and below the text on new lines.
func TestABlockIsPutBesideWhatIsThere(t *testing.T) {
	const text = "one two\nfour\nab"
	for _, tt := range []struct {
		keys, want string
		pos        int
	}{
		{"[ctrl+v]jlyp", "oonne two\nffoour\nab", 1},
		{"[ctrl+v]jlyw2P", "one onontwo\nfourfofo\nab", 4},
		{"[ctrl+v]jlyjjp", "one two\nfour\naonb\n fo", 14},
		{"[ctrl+v]j$yP", "one twoone two\nfour   four\nab", 0},
		{"[ctrl+v]jlywviwp", "one on\nfourfo\nab", 4},
		{"[ctrl+v]jlyGVP", "one two\nfour\non\nfo", 13},
		{"yiwll[ctrl+v]jjp", "oone two\nfoner\naone", 3},
		{"yy[ctrl+v]jp", "ne two\nour\none two\nab", 11},
		{"yy[ctrl+v]jP", "one two\nne two\nour\nab", 0},
	} {
		b := normal(text)
		b.input(typed(tt.keys)...)
		if b.String() != tt.want || b.Pos != tt.pos || b.Mode != "normal" {
			t.Errorf("%s: %q at %d in %s", tt.keys, b.String(), b.Pos, b.Mode)
		}
		if b.input("u"); b.String() != text {
			t.Errorf("%s is not undone at once: %q", tt.keys, b.String())
		}
	}
}

// TestDotRepeatsABlock from the cursor on.
func TestDotRepeatsABlock(t *testing.T) {
	b := normal("one\ntwo\nthree\nfour")
	if b.input(typed("[ctrl+v]jI# [esc]jj.")...); b.String() != "# one\n# two\n# three\n# four" {
		t.Fatalf("typed %q", b.String())
	}
	if b.input("u"); b.String() != "# one\n# two\nthree\nfour" {
		t.Fatalf("undo left %q", b.String())
	}
}

// TestTheCursorKeepsToTheEndOfLines after $ until it moves along one.
func TestTheCursorKeepsToTheEndOfLines(t *testing.T) {
	b := normal("one\nlonger\nsix")
	if b.input("$", "j"); b.Pos != 9 {
		t.Fatalf("$j went to %d", b.Pos)
	}
	if b.input("h", "k", "j"); b.Pos != 8 {
		t.Fatalf("hkj went to %d", b.Pos)
	}
}
