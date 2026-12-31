package vim

import (
	"strings"
	"testing"
)

// TestSubstitutionReadsPatternsAsVimDoes, as one step of undo and with the cursor on the last line it changed.
func TestSubstitutionReadsPatternsAsVimDoes(t *testing.T) {
	const text = "foo bar foo\n  foo baz\nqux\n\nend foo x/y a.b"
	for _, tt := range []struct{ line, want, notice string }{
		{"s/foo/X/", "X bar foo\n  foo baz\nqux\n\nend foo x/y a.b", "1 change on 1 line"},
		{"%s/foo/X/g", "X bar X\n  X baz\nqux\n\nend X x/y a.b", "4 changes on 3 lines"},
		{"%s#x/y#a/b#", "foo bar foo\n  foo baz\nqux\n\nend foo a/b a.b", "1 change on 1 line"},
		{"2,$s/FOO/X/i", "foo bar foo\n  X baz\nqux\n\nend X x/y a.b", "2 changes on 2 lines"},
		{".,+1s/^/> /", "> foo bar foo\n>   foo baz\nqux\n\nend foo x/y a.b", "2 changes on 2 lines"},
		{`%s/\(\w\+\) \(ba[rz]\)/\2 \1/`, "bar foo foo\n  baz foo\nqux\n\nend foo x/y a.b", "2 changes on 2 lines"},
		{`s/ ba.\{-}o/&\r/`, "foo bar fo\no\n  foo baz\nqux\n\nend foo x/y a.b", "1 change on 1 line"},
		{`2,3s/\n/,/`, "foo bar foo\n  foo baz,qux,\nend foo x/y a.b", "2 changes on 2 lines"},
		{`%s/a\.b\|qux//`, "foo bar foo\n  foo baz\n\n\nend foo x/y ", "2 changes on 2 lines"},
		{`%s/\vf(o+)/\1/g`, "oo bar oo\n  oo baz\nqux\n\nend oo x/y a.b", "4 changes on 3 lines"},
		{"%s/o*$/!/g", "foo bar f!\n  foo baz!\nqux!\n!\nend foo x/y a.b!", "5 changes on 5 lines"},
		{"%s/foo/X/gn", text, "4 matches on 3 lines"},
		{"s//X/", text, "there is no last search"},
		{"%s/FOO/X/", text, "not found: FOO"},
		{"9s/a/b/", text, "there is no line 9"},
		{"'<,'>s/a/b/", text, "nothing is selected"},
		{"s/a/b/c", text, "the flags of :s are g, i, I and n, not c"},
		{`s/o\ze /X/`, text, `\z is not supported in a pattern`},
		{`s/o/\u&/`, text, `\u is not supported in a replacement`},
		{`s/\(o/X/`, text, `the pattern is not valid: \(o`},
	} {
		b := normal(text)
		if !Substitutes(tt.line) {
			t.Errorf("%s is no substitution", tt.line)
		}
		b.Key(":", tt.line)
		if b.String() != tt.want || b.Notice != tt.notice || b.Mode != "normal" {
			t.Errorf("%s: %q in %s: %s", tt.line, b.String(), b.Mode, b.Notice)
		}
		if b.input("u"); tt.want != text && b.String() != text {
			t.Errorf("%s is not undone at once: %q", tt.line, b.String())
		}
	}

	for _, line := range []string{"set x", "settings.appearance", "s-x", "s.x", "s", "%s", "w", "s!", "s a/b/"} {
		if Substitutes(line) {
			t.Errorf("%s is a substitution", line)
		}
	}
}

// TestWordMarksKnowTheirSide of a word, or say that they are not supported there.
func TestWordMarksKnowTheirSide(t *testing.T) {
	const text = "ab cd ab\nfoo foo_1 xfoo\n"
	for _, tt := range []struct{ line, want string }{
		{`%s/\<./X/g`, "Xb Xd Xb\nXoo Xoo_1 Xfoo\n"},
		{`%s/.\>/X/g`, "aX cX aX\nfoX foo_X xfoX\n"},
		{`%s/\<\(foo\|cd\)\w*\>/X/g`, "ab X ab\nX X xfoo\n"},
		{`%s/\(ab\|foo\)\>\|\<c/X/g`, "X Xd X\nX foo_1 xX\n"},
		{`%s/b\>\n/X/`, "ab cd aXfoo foo_1 xfoo\n"},
		{`%s/\</X/g`, text},
		{`%s/o*\>/X/g`, text},
		{`%s/\<\( \|a\)/X/g`, text},
	} {
		b := normal(text)
		b.Key(":", tt.line)
		if refused := strings.Contains(b.Notice, "is not supported here"); b.String() != tt.want || refused != (tt.want == text) {
			t.Errorf("%s: %q: %s", tt.line, b.String(), b.Notice)
		}
	}
}

// TestSubstitutionTakesASelectionAndTheLastSearch, and leaves what a dot repeats.
func TestSubstitutionTakesASelectionAndTheLastSearch(t *testing.T) {
	b := normal("one\ntwo\nTwo\ntwo")
	b.input(typed("xgg*jVj")...)
	b.Key(":", "'<,'>s//X&/")
	if b.String() != "ne\ntwo\nTwo\ntwo" || b.Mode != "normal" || !strings.HasPrefix(b.Notice, "not found") {
		t.Fatalf("%q in %s: %s", b.String(), b.Mode, b.Notice)
	}
	b.input(typed("/two[enter]ggjVj")...)
	b.Key(":", "'<,'>s//X&/")
	if b.String() != "ne\nXtwo\nXTwo\ntwo" || b.Pos != 8 {
		t.Fatalf("%q at %d: %s", b.String(), b.Pos, b.Notice)
	}
	if b.input("."); b.String() != "ne\nXtwo\nTwo\ntwo" {
		t.Fatalf("the dot left %q", b.String())
	}
}
