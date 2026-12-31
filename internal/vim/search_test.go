package vim

import (
	"strings"
	"testing"
)

// TestCharacterFindsAreRepeated both ways, with counts, by operators and past a character a till search stands before.
func TestCharacterFindsAreRepeated(t *testing.T) {
	const text = "a,b,c,d,e\n,f"
	for _, tt := range []struct {
		at   int
		keys string
		pos  int
		text string
	}{
		{0, "f,;", 3, text}, {0, "f,2;", 5, text}, {0, "f,;,", 1, text}, {8, "F,;,", 7, text},
		{0, "t,;", 2, text}, {0, "t,;;", 4, text}, {8, "T,;", 6, text}, {4, "t,,", 2, text},
		{0, "f,9;", 1, text}, {4, ";", 4, text}, {7, "f,;", 7, text},
		{0, "f,d;", 1, "ac,d,e\n,f"}, {4, "f,d,", 3, "a,b,d,e\n,f"}, {0, "f,c9;", 1, text}, {0, "dfzx", 0, text[1:]},
		{0, "vf,;d", 0, "c,d,e\n,f"},
	} {
		b := normal(text)
		b.Pos = tt.at
		b.input(strings.Split(tt.keys, "")...)
		if b.Pos != tt.pos || b.String() != tt.text || b.Mode != "normal" {
			t.Errorf("%s at %d: %q at %d in %s", tt.keys, tt.at, b.String(), b.Pos, b.Mode)
		}
	}
}

// TestWordsUnderTheCursorAreFoundWhole, in any case, in the direction the search began.
func TestWordsUnderTheCursorAreFoundWhole(t *testing.T) {
	const text = "cat category Cat\nbobcat cat_ cat é"
	for _, tt := range []struct {
		at, pos int
		keys    string
	}{
		{0, 13, "*"}, {1, 13, "*"}, {0, 29, "2*"}, {0, 29, "*n"}, {0, 0, "*N"},
		{14, 0, "#"}, {14, 29, "#n"}, {14, 13, "#N"},
		{3, 4, "*"}, {33, 33, "*"}, {29, 13, "#"},
	} {
		b := normal(text)
		b.Pos = tt.at
		b.input(strings.Split(tt.keys, "")...)
		if b.Pos != tt.pos {
			t.Errorf("%s at %d leads to %d, want %d", tt.keys, tt.at, b.Pos, tt.pos)
		}
	}

	b := normal(text)
	b.input("*", "/", "c", "a", "t", "enter")
	if b.Pos != 20 {
		t.Fatalf("a typed search looked for a whole word: %d", b.Pos)
	}
	b.input("n", "n")
	if b.Pos != 29 {
		t.Fatalf("the search did not go on forward: %d", b.Pos)
	}
}
