package plugin

import (
	"strings"
	"testing"
)

// completionQueryFixture supplies a multibyte argument and a concrete alias identity for codec tests.
func completionQueryFixture(t testing.TB) (CompletionQuery, CommandBinding) {
	t.Helper()
	binding := CommandBinding{Kind: "plugin", Name: "probe", LookupName: "Probe", Callback: "execute", Owner: "config", Lease: "lease"}
	query, err := NewCompletionQuery(binding, "/Probe café tail", len("/Probe café"), "slash", false)
	if err != nil {
		t.Fatal(err)
	}
	return query, binding
}

// TestCompletionQueryPreservesParsedInput keeps raw suffixes and byte positions independent of aliases.
func TestCompletionQueryPreservesParsedInput(t *testing.T) {
	_, binding := completionQueryFixture(t)
	for _, test := range []struct {
		name, line, origin, argument, typed string
		bang                                bool
	}{
		{"slash", "/Probe café tail", "slash", "café tail", "Probe", false},
		{"colon", " \t: \tProbe\t  'open\t value  ", "colon", "'open\t value  ", "Probe", false},
		{"empty", "/Probe \t ", "slash", "", "Probe", false},
		{"repeated head", "/Probe \t Probe Probe", "slash", "Probe Probe", "Probe", false},
		{"opaque", "/Probe \n\x00\x1b\"unfinished", "slash", "\n\x00\x1b\"unfinished", "Probe", false},
		{"bang", ":Probe! \"a b\"  ", "colon", "\"a b\"  ", "Probe!", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			query, err := NewCompletionQuery(binding, test.line, len(test.line), test.origin, test.bang)
			if err != nil {
				t.Fatal(err)
			}
			want := CompletionQuery{Name: "probe", TypedName: test.typed, Origin: test.origin, Line: test.line, Argument: test.argument, Bang: test.bang, Cursor: len(test.line), ArgumentStart: len(test.line) - len(test.argument)}
			if query != want || query.Validate(binding) != nil {
				t.Fatalf("query lost exact input: got %+v, want %+v", query, want)
			}
		})
	}

	binding.LookupName = "Probe!"
	query, err := NewCompletionQuery(binding, "/Probe! value", len("/Probe! value"), "slash", false)
	if err != nil || query.Bang || query.TypedName != "Probe!" {
		t.Fatalf("literal alias changed bang semantics: %+v, %v", query, err)
	}
	if _, err := NewCompletionQuery(binding, "/Probe!! value", len("/Probe!! value"), "slash", true); err == nil {
		t.Fatal("literal alias accepted a second optional bang")
	}
}

// TestCompletionQueryRejectsForgedIdentity checks metadata against the actual parsed line.
func TestCompletionQueryRejectsForgedIdentity(t *testing.T) {
	query, binding := completionQueryFixture(t)
	for _, test := range []struct {
		name   string
		change func(*CompletionQuery)
	}{
		{"canonical", func(q *CompletionQuery) { q.Name = "other" }},
		{"alias case", func(q *CompletionQuery) { q.TypedName = "probe" }},
		{"bang", func(q *CompletionQuery) { q.Bang = true }},
		{"prefix", func(q *CompletionQuery) { q.Origin = "colon" }},
		{"suffix", func(q *CompletionQuery) { q.Argument = "tail" }},
		{"start", func(q *CompletionQuery) { q.ArgumentStart++ }},
		{"negative cursor", func(q *CompletionQuery) { q.Cursor = -1 }},
		{"head cursor", func(q *CompletionQuery) { q.Cursor = 1 }},
		{"rune cursor", func(q *CompletionQuery) { q.Cursor = len("/Probe caf") + 1 }},
		{"past end", func(q *CompletionQuery) { q.Cursor = len(q.Line) + 1 }},
	} {
		t.Run(test.name, func(t *testing.T) {
			changed := query
			test.change(&changed)
			if changed.Validate(binding) == nil {
				t.Fatalf("forged query accepted: %+v", changed)
			}
		})
	}

	for _, line := range []string{"/Probe", "/probe value", "/Probe! value", "//Probe value", ":Probe value", "\u00a0/Probe value", "/Probe\nvalue", "/Probe \xff"} {
		if _, err := NewCompletionQuery(binding, line, len(line), "slash", false); err == nil {
			t.Errorf("invalid argument query accepted: %q", line)
		}
	}
	if _, err := NewCompletionQuery(CommandBinding{Kind: "native", Name: "q", LookupName: "q"}, ":q value", 8, "colon", false); err == nil {
		t.Fatal("native command acquired completion authority")
	}
}

// TestCompletionQueryByteLimits separates the full line budget from the unchanged argument budget.
func TestCompletionQueryByteLimits(t *testing.T) {
	_, binding := completionQueryFixture(t)
	for _, argument := range []string{strings.Repeat("x", 8192), strings.Repeat("é", 4096)} {
		line := "/Probe " + argument
		if _, err := NewCompletionQuery(binding, line, len(line), "slash", false); err != nil {
			t.Fatalf("exact argument byte limit rejected: %v", err)
		}
		line += "x"
		if _, err := NewCompletionQuery(binding, line, len(line), "slash", false); err == nil {
			t.Fatal("8193-byte argument accepted")
		}
	}

	line := "/Probe" + strings.Repeat(" ", 16384-len("/Probe")-len("é")) + "é"
	if len(line) != 16384 {
		t.Fatal("incorrect independent full-line boundary fixture")
	}
	query, err := NewCompletionQuery(binding, line, len(line), "slash", false)
	if err != nil || query.Argument != "é" {
		t.Fatalf("exact full-line byte limit rejected: %v", err)
	}
	line = " " + line
	if _, err := NewCompletionQuery(binding, line, len(line), "slash", false); err == nil {
		t.Fatal("16385-byte line accepted")
	}
}
