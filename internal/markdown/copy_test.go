package markdown

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/config/configtest"
)

func TestWrappedSourceCoordinates(t *testing.T) {
	for _, tc := range []struct {
		text   string
		width  int
		rows   []string
		cells  []int
		copies []CopySpan
	}{
		{"1\ufe0f\u20e3xy", 1, []string{"1", "\ufe0f\u20e3x", "y"}, []int{0, 1, 3},
			[]CopySpan{{Text: "1", Width: 1}, {Text: "\ufe0f\u20e3x", Start: 1, Width: 1}, {Text: "y", Start: 8, Width: 1}}},
		{"🇺\x1b[31m🇸\x1b[0mx", 2, []string{"🇺", "\x1b[31m🇸\x1b[0m", "\x1b[31m\x1b[0mx"}, []int{0, 2, 2},
			[]CopySpan{{Text: "🇺", Width: 2}, {Text: "🇸", Start: 4, Width: 2}, {Text: "x", Start: 8, Width: 1}}},
		{"same  same   last", 9, []string{"same", "same", "last"}, []int{0, 6, 13},
			[]CopySpan{{Text: "same", Width: 4}, {Text: "same", Before: "  ", Start: 6, Width: 4}, {Text: "last", Before: "   ", Start: 13, Width: 4}}},
		{"a\tb\n\nc", 2, []string{"a", "b", "", "c"}, []int{0, 1, 2, 2},
			[]CopySpan{{Text: "a", Width: 1}, {Text: "b", Before: "\t", Start: 2, Width: 1}, {Before: "\n", Start: 4}, {Text: "c", Before: "\n", Start: 5, Width: 1}}},
	} {
		rows, cells, copies := textLines(tc.text, tc.width, false, true)
		if !reflect.DeepEqual(rows, tc.rows) || !reflect.DeepEqual(cells, tc.cells) || !reflect.DeepEqual(copies, tc.copies) {
			t.Fatalf("%q: rows %q cells %v copies %+v; want rows %q cells %v copies %+v", tc.text, rows, cells, copies, tc.rows, tc.cells, tc.copies)
		}
	}
}

func TestCopySourcesMatchPaintedFragments(t *testing.T) {
	for _, tc := range []struct {
		name, source string
		width        int
		paint, copy  string
	}{
		{"spaces", "same  same   last", 9, "same\nsame\nlast",
			`0/0/0: 0@0+4 "same" before ""` + "\n" + `0/0/0: 6@0+4 "same" before "  "` + "\n" + `0/0/0: 13@0+4 "last" before "   "`},
		{"code", "```go\n  a界b cdef\n\n```", 8, "╭─ go\n│   a界b\n cdef\n│ \n╰───────",
			`1/0/0: 0@2+6 "  a界b" before ""` + "\n" + `1/0/0: 7@0+5 " cdef" before ""` + "\n" + `2/0/0: 0@2+0 "" before ""`},
		{"code spaces", "```\n    \n```", 4, "╭─ \n│   \n  \n╰───",
			`1/0/0: 0@2+2 "  " before ""` + "\n" + `1/0/0: 2@0+2 "  " before ""`},
		{"quote", "> a b c d e", 6, "│ a b\n│ c d\n│ e",
			`0/0/0: 0@2+3 "a b" before ""` + "\n" + `0/0/0: 4@2+3 "c d" before " "` + "\n" + `0/0/0: 8@2+1 "e" before " "`},
		{"list", "- one two three", 10, "• one two\n  three",
			`0/0/0: 0@2+7 "one two" before ""` + "\n" + `0/0/0: 8@2+5 "three" before " "`},
		{"narrow list", "    - one two", 7, "    •\none two", `0/0/0: 0@0+7 "one two" before ""`},
		{"unicode", "界é🙂 abc", 5, "界é🙂\nabc",
			`0/0/0: 0@0+5 "界é🙂" before ""` + "\n" + `0/0/0: 11@0+3 "abc" before " "`},
		{"table", "| a | b | c |\n| --- | --- | --- |\n| aa | | cc |", 30, "┌────┬───┬────┐\n│ a  │ b │ c  │\n├────┼───┼────┤\n│ aa │   │ cc │\n└────┴───┴────┘",
			`0/0/0: 0@2+1 "a" before ""` + "\n" + `0/0/1: 0@7+1 "b" before ""` + "\n" + `0/0/2: 0@11+1 "c" before ""` + "\n" +
				`2/0/0: 0@2+2 "aa" before ""` + "\n" + `2/0/1: 0@8+0 "" before ""` + "\n" + `2/0/2: 0@11+2 "cc" before ""`},
		{"wrapped table", "| a | b |\n| --- | --- |\n| one two three | six seven eight |", 24, "┌──────────┬───────────┐\n│ a        │ b         │\n├──────────┼───────────┤\n│ one two  │ six seven │\n│ three    │ eight     │\n└──────────┴───────────┘",
			`0/0/0: 0@2+1 "a" before ""` + "\n" + `0/0/1: 0@13+1 "b" before ""` + "\n" +
				`2/0/0: 0@2+7 "one two" before ""` + "\n" + `2/0/1: 0@13+9 "six seven" before ""` + "\n" +
				`2/1/0: 8@2+5 "three" before " "` + "\n" + `2/1/1: 10@13+5 "eight" before " "`},
		{"narrow table", "| long | b |\n| --- | --- |\n| one two | |", 7, "long:\none two\nb: \n",
			`2/1/0: 0@0+7 "one two" before ""` + "\n" + `2/2/1: 0@3+0 "" before ""`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows, _ := Render(tc.source, tc.width, configtest.Themed().Palette(), 0)
			var copied []string
			for _, row := range rows {
				for _, span := range row.Copy {
					copied = append(copied, fmt.Sprintf("%d/%d/%d: %d@%d+%d %q before %q", row.Source, row.Part, span.Field, span.Start, span.Column, span.Width, span.Text, span.Before))
				}
			}
			if got := plainRows(rows); got != tc.paint {
				t.Fatalf("painted rows:\n%q\nwant:\n%q", got, tc.paint)
			}
			if got := strings.Join(copied, "\n"); got != tc.copy {
				t.Fatalf("copy fragments:\n%s\nwant:\n%s", got, tc.copy)
			}
		})
	}
}

func TestCopyTransformationRetainsEmptyLinesAndByteOffsets(t *testing.T) {
	for _, tc := range []struct {
		text string
		want []CopySpan
	}{
		{"a\n\nb\n", []CopySpan{{Text: "a", Width: 1}, {Before: "\n", Start: 2}, {Text: "b", Before: "\n", Start: 3, Width: 1}, {Before: "\n", Start: 5}}},
		{"a    \n\nb", []CopySpan{{Text: "a", Width: 1}, {Before: "    \n", Start: 6}, {Text: "b", Before: "\n", Start: 7, Width: 1}}},
	} {
		calls := 0
		rows, _ := Render("value", 4, configtest.Themed().Palette(), 0, func(string) string {
			calls++
			return tc.text
		})
		if calls != 1 || len(rows) != len(tc.want) {
			t.Fatalf("transform %q: calls %d, rows %+v", tc.text, calls, rows)
		}
		for i, row := range rows {
			if len(row.Copy) != 1 || row.Copy[0] != tc.want[i] || ansi.Strip(row.Text) != tc.want[i].Text {
				t.Fatalf("transform %q row %d: %+v, want %+v", tc.text, i, row, tc.want[i])
			}
		}
	}
}

func TestWrappedTableCopyOmitsPaddingRows(t *testing.T) {
	rows, _ := Render("| a | b |\n| --- | --- |\n| | one two three four five |", 24, configtest.Themed().Palette(), 0)
	var empty, content []CopySpan
	for _, row := range rows {
		if row.Source != 2 || row.Region != "table" {
			continue
		}
		for _, span := range row.Copy {
			if span.Field == 0 {
				empty = append(empty, span)
			} else {
				content = append(content, span)
			}
		}
	}
	if len(empty) != 1 || empty[0].Text != "" || empty[0].Width != 0 || len(content) != 2 || content[0].Text != "one two three" || content[1].Text != "four five" || content[1].Start != 14 || content[1].Before != " " {
		t.Fatalf("empty field %+v, wrapped field %+v", empty, content)
	}
}
