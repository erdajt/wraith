package plugin

import (
	"strings"
	"testing"
)

// FuzzEventGlobMatchesReference compares wildcard matching with an independent rune-based dynamic program.
func FuzzEventGlobMatchesReference(f *testing.F) {
	for _, seed := range [][2]string{{"", ""}, {"*a?", "α/a"}, {"?*?*?", "mixed"}, {`\[]{},`, "punctuation"}} {
		f.Add([]byte(seed[0]), []byte(seed[1]))
	}
	f.Fuzz(func(t *testing.T, source, value []byte) {
		alphabet := []rune{'a', 'β', '/', '*', '?', '\\', '[', ']', '{', '}', ',', '.', '$'}
		type token struct {
			kind byte
			text rune
		}
		var pattern strings.Builder
		tokens := make([]token, 0, min(len(source), 32))
		for _, character := range source[:min(len(source), 32)] {
			entry := token{kind: character % 3, text: alphabet[int(character/3)%len(alphabet)]}
			tokens = append(tokens, entry)
			switch entry.kind {
			case 0:
				pattern.WriteByte('*')
			case 1:
				pattern.WriteByte('?')
			case 2:
				if strings.ContainsRune(`\*?[]{},`, entry.text) {
					pattern.WriteByte('\\')
				}
				pattern.WriteRune(entry.text)
			}
		}
		subject := make([]rune, 0, min(len(value), 64))
		for _, character := range value[:min(len(value), 64)] {
			subject = append(subject, alphabet[int(character)%len(alphabet)])
		}

		positions := make([]bool, len(subject)+1)
		positions[0] = true
		for _, entry := range tokens {
			next := make([]bool, len(positions))
			for index := range positions {
				switch entry.kind {
				case 0:
					next[index] = positions[index] || index > 0 && next[index-1]
				case 1:
					next[index] = index > 0 && positions[index-1]
				case 2:
					next[index] = index > 0 && positions[index-1] && subject[index-1] == entry.text
				}
			}
			positions = next
		}
		compiled, err := compileEventGlob(pattern.String())
		if err != nil {
			t.Fatal(err)
		}
		if got, want := compiled.MatchString(string(subject)), positions[len(subject)]; got != want {
			t.Fatalf("pattern %q, subject %q: got %v, want %v", pattern.String(), string(subject), got, want)
		}
	})
}

// FuzzEventGlobCompiler exercises rich syntax and malformed input without exposing regex operations.
func FuzzEventGlobCompiler(f *testing.F) {
	for _, pattern := range []string{"", "{a,{b,c}}", "[α-γ]", `[^\]]`, "a,b", "{,}", `\p{L}`, "[", "}"} {
		f.Add(pattern, "subject/β")
	}
	f.Fuzz(func(t *testing.T, pattern, subject string) {
		if len(pattern) > 1025 || len(subject) > 4096 {
			t.Skip()
		}
		first, firstErr := compileEventGlob(pattern)
		second, secondErr := compileEventGlob(pattern)
		if (firstErr == nil) != (secondErr == nil) {
			t.Fatal("repeated compilation changed validity")
		}
		if firstErr != nil {
			if first != nil || second != nil {
				t.Fatal("invalid pattern retained a matcher")
			}
			return
		}
		if first.String() != second.String() || first.MatchString(subject) != second.MatchString(subject) {
			t.Fatal("repeated compilation changed matching")
		}
	})
}
