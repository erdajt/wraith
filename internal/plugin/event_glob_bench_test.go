package plugin

import (
	"fmt"
	"strings"
	"testing"
)

// compile and match a full batch without a cache.
func BenchmarkEventGlobCompileMatch(b *testing.B) {
	patterns := make([]string, 512)
	for index := range patterns {
		patterns[index] = fmt.Sprintf("{scope,project}/item-%d/[a-z]*", index)
	}
	b.ReportAllocs()
	for b.Loop() {
		for _, pattern := range patterns {
			compiled, err := compileEventGlob(pattern)
			if err != nil {
				b.Fatal(err)
			}
			compiled.MatchString("scope/item-511/selected")
		}
	}
}

// measure maximum patterns across literal, overlapping wildcard and failing matches.
func BenchmarkEventGlobMaximumPattern(b *testing.B) {
	for _, test := range []struct {
		name    string
		pattern string
		subject string
		want    bool
	}{
		{"literal", strings.Repeat("a", 1024), strings.Repeat("a", 1024), true},
		{"wildcards", strings.Repeat("*a", 512), strings.Repeat("a", 4096), true},
		{"failing wildcards", strings.Repeat("*a", 500) + "b", strings.Repeat("a", 4096), false},
	} {
		b.Run(test.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				compiled, err := compileEventGlob(test.pattern)
				if err != nil {
					b.Fatal(err)
				}
				if compiled.MatchString(test.subject) != test.want {
					b.Fatal("unexpected match")
				}
			}
		})
	}
}
