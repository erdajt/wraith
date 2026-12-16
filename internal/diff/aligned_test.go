package diff

import (
	"reflect"
	"strings"
	"testing"
)

func TestAlignedPreservesSourceLines(t *testing.T) {
	for name, c := range map[string]struct {
		before, after string
		want          []Row
	}{
		"empty":          {"", "", []Row{{0, 0, false}}},
		"insert":         {"a\nb", "a\nx\nb", []Row{{0, 0, false}, {-1, 1, true}, {1, 2, false}}},
		"delete":         {"a\nx\nb", "a\nb", []Row{{0, 0, false}, {1, -1, true}, {2, 1, false}}},
		"replace":        {"a\nb\nc\nz", "a\nx\nz", []Row{{0, 0, false}, {1, 1, true}, {2, -1, true}, {3, 2, false}}},
		"add newline":    {"a", "a\n", []Row{{0, 0, false}, {-1, 1, true}}},
		"remove newline": {"a\n", "a", []Row{{0, 0, false}, {1, -1, true}}},
		"blanks":         {"\na\n\nb\n", "\na\n\nx\nb\n", nil},
		"create":         {"", "one\ntwo\n", nil},
		"clear":          {"one\ntwo\n", "", nil},
		"fallback":       {strings.Repeat("old\n", furthest+1), strings.Repeat("new\n", furthest+1), nil},
	} {
		t.Run(name, func(t *testing.T) {
			rows := Aligned(c.before, c.after)
			if c.want != nil && !reflect.DeepEqual(rows, c.want) {
				t.Fatalf("alignment: got %v, want %v", rows, c.want)
			}
			source := [2][]string{strings.Split(c.before, "\n"), strings.Split(c.after, "\n")}
			var restored [2][]string
			for _, row := range rows {
				if row.Before == -1 && row.After == -1 {
					t.Fatal("alignment contains a row with no source")
				}
				for side, index := range []int{row.Before, row.After} {
					if index == -1 {
						continue
					}
					if index != len(restored[side]) || index >= len(source[side]) {
						t.Fatalf("side %d: source index %d follows %d lines", side, index, len(restored[side]))
					}
					restored[side] = append(restored[side], source[side][index])
				}
				if !row.Changed && (row.Before < 0 || row.After < 0 || source[0][row.Before] != source[1][row.After]) {
					t.Fatalf("unchanged row does not match: %+v", row)
				}
			}
			for side, original := range []string{c.before, c.after} {
				if len(restored[side]) != len(source[side]) || strings.Join(restored[side], "\n") != original {
					t.Fatalf("side %d lost or invented source text", side)
				}
			}
		})
	}
}
