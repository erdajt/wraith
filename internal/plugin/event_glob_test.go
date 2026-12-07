package plugin

import (
	"fmt"
	"strings"
	"testing"
)

// TestEventGlobGrammar defines generic subject matching independently of filesystem rules.
func TestEventGlobGrammar(t *testing.T) {
	for _, test := range []struct {
		pattern string
		subject string
		want    bool
	}{
		{"", "", true},
		{"", "value", false},
		{"scope/web", "scope/web", true},
		{"scope/web", "other/scope/web", false},
		{"scope/web", "scope/web/child", false},
		{"scope/web", "SCOPE/web", false},
		{"*", "", true},
		{"*", "scope/web/child", true},
		{"***", "scope/web", true},
		{"a*b", "ab", true},
		{"a*b", "a/child/b", true},
		{"a*b", "a/child/b/suffix", false},
		{"a*b*c", "abxxbxxc", true},
		{"?", "", false},
		{"?", "界", true},
		{"?", "𐐀", true},
		{"?", "é", false},
		{"??", "é", true},
		{"?", "/", true},
		{`\*`, "*", true},
		{`\?`, "?", true},
		{`\\`, `\`, true},
		{`a\,b`, "a,b", true},
		{`\{a\}`, "{a}", true},
		{`\[a\]`, "[a]", true},
		{`\d`, "d", true},
		{`\d`, "7", false},
		{`\p{L}`, "pL", true},
		{"a.b", "a.b", true},
		{"a.b", "acb", false},
		{"(a)+|^$", "(a)+|^$", true},
		{"(a)+|^$", "aaa", false},
		{"(?i)a", "A", false},
		{"a{2}", "a2", true},
		{"a{2}", "aa", false},
		{"[abc]", "b", true},
		{"[abc]", "d", false},
		{"[a-cx-z]", "y", true},
		{"[a-cx-z]", "q", false},
		{"[^a-c]", "z", true},
		{"[^a-c]", "b", false},
		{"[!a]", "!", true},
		{"[!a]", "a", true},
		{"[!a]", "b", false},
		{"[]]", "]", true},
		{"[^]]", "]", false},
		{"[^]]", "x", true},
		{`[\]]`, "]", true},
		{`[\^]`, "^", true},
		{`[\\]`, `\`, true},
		{`[\[]`, "[", true},
		{`[a\&\&b]`, "&", true},
		{"]", "]", true},
		{"[-a]", "-", true},
		{"[a-]", "-", true},
		{`[a\-z]`, "m", false},
		{`[a\-z]`, "-", true},
		{"[α-γ]", "β", true},
		{"[α-γ]", "δ", false},
		{"[,]", ",", true},
		{"[{}]", "{", true},
		{"{web,api}/?", "api/x", true},
		{"{web,api}/?", "other/x", false},
		{"{web,{api,db}}", "db", true},
		{"{a,b}{c,d}", "bd", true},
		{"{a,b}{c,d}", "abcd", false},
		{"{only}", "only", true},
		{"{}", "", true},
		{"{,suffix}", "", true},
		{"{prefix,}", "prefix", true},
		{"left,right", "right", true},
		{"left,right", "left,right", false},
		{",", "", true},
		{"a,{b,c}", "c", true},
		{`{a\,b,c}`, "a,b", true},
		{"~/scope", "~/scope", true},
		{"$TARGET", "$TARGET", true},
		{"<buffer>", "<buffer>", true},
		{"*.lua", "/tmp/config/init.lua", true},
		{"init.lua", "/tmp/config/init.lua", false},
	} {
		t.Run(fmt.Sprintf("%q/%q", test.pattern, test.subject), func(t *testing.T) {
			compiled, err := compileEventGlob(test.pattern)
			if err != nil {
				t.Fatal(err)
			}
			if got := compiled.MatchString(test.subject); got != test.want {
				t.Fatalf("match = %v, want %v", got, test.want)
			}
		})
	}
}

// TestEventGlobRejectsMalformedInput keeps syntax errors distinct from a valid nonmatch.
func TestEventGlobRejectsMalformedInput(t *testing.T) {
	for _, pattern := range []string{
		`\`, "[", "[]", "[^]", "[a", "[z-a]", "[γ-α]", "{", "}", "{a,b", "a,b}",
		"[[:alpha:]]", "[a&&b]", "[a-b-c]", "[--0]", "[a--]",
		string([]byte{255}), string([]byte{192, 128}), string([]byte{237, 160, 128}),
	} {
		t.Run(fmt.Sprintf("%q", pattern), func(t *testing.T) {
			if compiled, err := compileEventGlob(pattern); err == nil || compiled != nil {
				t.Fatal("malformed pattern produced a matcher")
			}
		})
	}
	if _, err := compileEventGlob("before\x7fafter"); err == nil {
		t.Fatal("del control character accepted")
	}
	for character := byte(0); character < 32; character++ {
		if _, err := compileEventGlob(string(character)); err == nil {
			t.Fatalf("control byte %d accepted", character)
		}
	}
}

// TestEventGlobBounds checks limits before nested alternatives can multiply parsing work.
func TestEventGlobBounds(t *testing.T) {
	for _, test := range []struct {
		name    string
		pattern string
		valid   bool
	}{
		{"source at limit", strings.Repeat("x", 1024), true},
		{"source overflow", strings.Repeat("x", 1025), false},
		{"unicode at byte limit", strings.Repeat("é", 512), true},
		{"unicode byte overflow", strings.Repeat("é", 513), false},
		{"depth at limit", strings.Repeat("{", 8) + "x" + strings.Repeat("}", 8), true},
		{"depth overflow", strings.Repeat("{", 9) + "x" + strings.Repeat("}", 9), false},
		{"alternatives at limit", strings.Repeat("x,", 63) + "x", true},
		{"alternatives overflow", strings.Repeat("x,", 64) + "x", false},
		{"separate group budget", strings.Repeat("{a,b}", 63), true},
		{"separate group overflow", strings.Repeat("{a,b}", 64), false},
	} {
		t.Run(test.name, func(t *testing.T) {
			compiled, err := compileEventGlob(test.pattern)
			if (err == nil) != test.valid || (compiled != nil) != test.valid {
				t.Fatalf("compile result = %v, want valid %v", err, test.valid)
			}
		})
	}
	compiled, err := compileEventGlob(strings.Repeat("*a", 500) + "b")
	if err != nil {
		t.Fatal(err)
	}
	if compiled.MatchString(strings.Repeat("a", 4096)) {
		t.Fatal("hostile nonmatch accepted")
	}
}
