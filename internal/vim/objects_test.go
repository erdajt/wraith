package vim

import (
	"strings"
	"testing"
)

const (
	call  = `f(a, (b c), "d") x`
	block = "if x {\n  one\n  two\n}\nend"
	parts = "one\ntwo\n\n\nthree"
)

// TestTextObjectsCoverWhatVimCovers with an operator. the cursor starts on the first | of the text.
func TestTextObjectsCoverWhatVimCovers(t *testing.T) {
	for _, tt := range []struct{ from, keys, text, register string }{
		{"one |two  three", "diw", "one   three", "two"},
		{"one |two  three", "daw", "one three", "two  "},
		{"one |two\nthree", "daw", "one\nthree", " two"},
		{"one t|wo three x", "d2aw", "one x", "two three "},
		{"|one\n\ntwo", "jdiw", "one\n\ntwo", "kept"},

		{`say "o|ne two" now`, `di"`, `say "" now`, "one two"},
		{`say "o|ne two" now`, `da"`, `say now`, `"one two" `},
		{`say "one" and "tw|o"`, `da"`, `say "one" and`, ` "two"`},
		{`|say "one" now`, `di"`, `say "" now`, "one"},
		{`say "one|" now`, `di"`, `say "" now`, "one"},
		{`say "a\"b|c" now`, `di"`, `say "" now`, `a\"bc`},
		{"it 'i|s' so", "di'", "it '' so", "is"},
		{"run `ls| -l`", "di`", "run ``", "ls -l"},
		{"say \"on|e\ntwo\"", `di"`, "say \"one\ntwo\"", "kept"},

		{"f(a, (|b c), d)", "di(", "f(a, (), d)", "b c"},
		{"f(a, (|b c), d)", "da)", "f(a, , d)", "(b c)"},
		{"f(a, (|b c), d)", "d2ib", "f()", "a, (b c), d"},
		{"f(|a, (b c), d)", "dib", "f()", "a, (b c), d"},
		{"f(a, (b c)|)", "dib", "f()", "a, (b c)"},
		{"f |(a)", "di(", "f ()", "a"},
		{"f(a|", "di(", "f(a", "kept"},
		{"|f(a) (b)", "di(", "f() (b)", "a"},
		{"|x\n[a]", "da[", "x\n", "[a]"},
		{"|x) (a)", "di(", "x) (a)", "kept"},
		{"|x (a (b))", "d2i(", "x (a (b))", "kept"},
		{"a[i|]", "di[", "a[]", "i"},
		{"a[i|]", "da]", "a", "[i]"},
		{"<i|>", "di<", "<>", "i"},
		{"<i|>", "da>", "", "<i>"},
		{"x {| y }", "diB", "x {}", " y "},
		{"if x {\n  o|ne\n  two\n}\nend", "di{", "if x {\n}\nend", "  one\n  two\n"},
		{"if x {\n  o|ne\n  two\n}\nend", "da}", "if x \nend", "{\n  one\n  two\n}"},

		{"one\nt|wo\n\n\nthree", "dip", "\n\nthree", "one\ntwo\n"},
		{"one\nt|wo\n\n\nthree", "dap", "three", "one\ntwo\n\n\n"},
		{"one\n\nt|wo", "dap", "one", "\ntwo\n"},
		{"one\n|\n \ntwo", "dip", "one\ntwo", "\n \n"},
		{"one\n|\n \ntwo\nx", "dap", "one", "\n \ntwo\nx\n"},
	} {
		t.Run(tt.from+" "+tt.keys, func(t *testing.T) {
			b := New()
			b.Text, b.Mode, b.Register = []rune(strings.Replace(tt.from, "|", "", 1)), "normal", []rune("kept")
			b.Pos = len([]rune(tt.from[:strings.Index(tt.from, "|")]))
			b.input(strings.Split(tt.keys, "")...)
			if b.String() != tt.text || string(b.Register) != tt.register || b.Mode != "normal" || b.Pending != "" {
				t.Fatalf("text %q register %q in %s", b.String(), string(b.Register), b.Mode)
			}
		})
	}
}

// TestChangedTextObjectsTypeInPlace, also in brackets and quotes with nothing in them.
func TestChangedTextObjectsTypeInPlace(t *testing.T) {
	for _, tt := range []struct {
		from string
		at   int
		keys string
		text string
	}{
		{`say ""`, 5, `ci"`, `say "x"`},
		{"f()", 2, "ci(", "f(x)"},
		{block, 10, "ci{", "if x {\nx\n}\nend"},
		{parts, 0, "cip", "x\n\n\nthree"},
		{"one\n\ntwo", 4, "ciw", "one\nx\ntwo"},
	} {
		b := New()
		b.Text, b.Pos, b.Mode = []rune(tt.from), tt.at, "normal"
		b.input(append(strings.Split(tt.keys, ""), "x", "esc")...)
		if b.String() != tt.text {
			t.Errorf("%s in %q: %q", tt.keys, tt.from, b.String())
		}
	}
}

// TestVisualTextObjectsGrow by the next word or paragraph and to the brackets around those selected.
func TestVisualTextObjectsGrow(t *testing.T) {
	for _, tt := range []struct {
		text       string
		at         int
		keys, want string
		mode       string
	}{
		{call, 6, "viw", "b", "visual"},
		{"one two three", 5, "viwiwiw", "two three", "visual"},
		{call, 8, "vhiw", "b c", "visual"},
		{call, 7, "vi(", "b c", "visual"},
		{call, 7, "vi(a(", "(b c)", "visual"},
		{call, 7, "va(a(", `(a, (b c), "d")`, "visual"},
		{call, 7, "v2i(", `a, (b c), "d"`, "visual"},
		{call, 0, "vi(", `a, (b c), "d"`, "visual"},
		{"a b (c)", 0, "vli(", "a ", "visual"},
		{call, 13, `vi"`, "d", "visual"},
		{call, 0, "vi[", "f", "visual"},
		{block, 10, "vi{", "  one\n  two\n", "visual"},
		{parts, 0, "vip", "one\ntwo\n", "visual-line"},
		{parts, 0, "vipip", "one\ntwo\n\n\n", "visual-line"},
		{parts, 0, "Vap", "one\ntwo\n\n\n", "visual-line"},
	} {
		b := New()
		b.Text, b.Pos, b.Mode = []rune(tt.text), tt.at, "normal"
		b.input(strings.Split(tt.keys, "")...)
		left, right := b.Selection()
		if b.Mode != tt.mode || string(b.Text[left:right]) != tt.want {
			t.Errorf("%s at %d of %q selects %q in %s", tt.keys, tt.at, tt.text, string(b.Text[left:right]), b.Mode)
		}
	}
}
