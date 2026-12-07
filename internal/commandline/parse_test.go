package commandline

import (
	"strings"
	"testing"
)

// TestParsePreservesArguments distinguishes command separators from opaque argument bytes.
func TestParsePreservesArguments(t *testing.T) {
	for _, test := range []struct {
		line string
		want Command
	}{
		{"", Command{}},
		{" \t", Command{}},
		{"/", Command{}},
		{" \t: \tprobe\t  alpha  beta \t", Command{"probe", "alpha  beta \t"}},
		{"/probe 'unfinished ", Command{"probe", "'unfinished "}},
		{"probe\t\t", Command{"probe", ""}},
		{"probe first\nsecond\x00\x7f\u0085", Command{"probe", "first\nsecond\x00\x7f\u0085"}},
		{"probe\t雪 λ ", Command{"probe", "雪 λ "}},
		{"q!", Command{"q!", ""}},
		{"probe!! value", Command{"probe!!", "value"}},
		{"//probe value", Command{"/probe", "value"}},
		{":/probe value", Command{"/probe", "value"}},
		{"probe\nvalue", Command{"probe\nvalue", ""}},
	} {
		t.Run(test.line, func(t *testing.T) {
			if got := Parse(test.line); got != test.want {
				t.Fatalf("Parse(%q) = %#v, want %#v", test.line, got, test.want)
			}
		})
	}
}

// TestValidateArgumentBounds rejects truncation without imposing a shell or single-line grammar.
func TestValidateArgumentBounds(t *testing.T) {
	for _, test := range []struct {
		name, argument string
		valid          bool
	}{
		{"empty", "", true},
		{"opaque", "\x00\x01\t\n\r\x1b\x7f\u0085\u009f'\\$()", true},
		{"ascii boundary", strings.Repeat("a", 8192), true},
		{"unicode boundary", strings.Repeat("雪", 2730) + "ab", true},
		{"ascii overflow", strings.Repeat("a", 8193), false},
		{"unicode overflow", strings.Repeat("雪", 2731), false},
		{"invalid utf8", "private-value\xff", false},
		{"partial rune", "\xe9\x9b", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			err := ValidateArgument(test.argument)
			if (err == nil) != test.valid {
				t.Fatalf("validation = %v, want valid %v", err, test.valid)
			}
			if err != nil && strings.Contains(err.Error(), "private-value") {
				t.Fatal("validation exposed the argument")
			}
		})
	}
}

// FuzzParseCommandArguments checks that lexical parsing never rewrites a supplied suffix.
func FuzzParseCommandArguments(f *testing.F) {
	for _, seed := range []string{"", "a  b\t", "雪\n\x00", "\xff", "'unfinished", "/probe!\targ"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, value string) {
		got := Parse(value)
		if !strings.HasSuffix(value, got.Argument) {
			t.Fatal("parser fabricated argument bytes")
		}

		argument := "x" + value
		got = Parse(" \t:/probe\t \t" + argument)
		if got.Name != "/probe" || got.Argument != argument {
			t.Fatal("parser changed an opaque argument or stripped multiple prefixes")
		}
	})
}
