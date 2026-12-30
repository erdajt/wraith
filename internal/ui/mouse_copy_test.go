package ui

import (
	"reflect"
	"strings"
	"testing"

	"github.com/erdajt/wraith/internal/config"
	"github.com/erdajt/wraith/internal/markdown"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/variables"
)

func TestMouseCopyPaintedTextAndRanges(t *testing.T) {
	for _, tc := range []struct {
		name, source, want string
		width, painted     int
		from, to           mousePoint
		ranges             []mouseRange
	}{
		{"wrapped spaces", "same  same   last", "ame  same   las", 9, 9, mousePoint{0, 1}, mousePoint{2, 2}, []mouseRange{{0, 1, 4}, {1, 0, 4}, {2, 0, 3}}},
		{"code and blank", "```go\n  a界b cdef\n\n```", "a界b cdef\n", 8, 8, mousePoint{1, 4}, mousePoint{3, 2}, []mouseRange{{1, 4, 8}, {2, 0, 5}}},
		{"whole graphemes", "界é🙂 abc", "界é🙂", 5, 5, mousePoint{0, 1}, mousePoint{0, 3}, []mouseRange{{0, 0, 5}}},
		{"clipped grapheme", "界é🙂 abc", "界é", 5, 4, mousePoint{0, 0}, mousePoint{0, 99}, []mouseRange{{0, 0, 3}}},
		{"crossed zero-cell separator", "a\u200bb", "a\u200bb", 10, 10, mousePoint{0, 0}, mousePoint{0, 1}, []mouseRange{{0, 0, 2}}},
		{"uncrossed zero-cell separator", "a\u200bb", "b", 10, 10, mousePoint{0, 1}, mousePoint{0, 1}, []mouseRange{{0, 1, 2}}},
		{"quote", "> a b c d e", "b c d e", 6, 6, mousePoint{0, 4}, mousePoint{2, 2}, []mouseRange{{0, 4, 5}, {1, 2, 5}, {2, 2, 3}}},
		{"list", "- one two three", "one two three", 10, 10, mousePoint{0, 0}, mousePoint{1, 9}, []mouseRange{{0, 2, 9}, {1, 2, 7}}},
		{"crossed table fields", "| a | b |\n| --- | --- |\n| one two three | six seven eight |", "three\tsix seven", 24, 24, mousePoint{3, 13}, mousePoint{4, 6}, []mouseRange{{3, 13, 22}, {4, 2, 7}}},
		{"empty middle field", "| a | b | c |\n| --- | --- | --- |\n| aa | | cc |", "aa\t\tcc", 30, 30, mousePoint{3, 2}, mousePoint{3, 12}, []mouseRange{{3, 2, 4}, {3, 11, 13}}},
		{"empty field alone", "| a | b | c |\n| --- | --- | --- |\n| aa | | cc |", "", 30, 30, mousePoint{3, 7}, mousePoint{3, 9}, nil},
		{"table padding", "| a | b |\n| --- | --- |\n| | one two three four five |", "", 24, 24, mousePoint{4, 0}, mousePoint{4, 4}, nil},
		{"narrow table labels", "| long | b |\n| --- | --- |\n| one two | |", "one two", 7, 7, mousePoint{0, 0}, mousePoint{3, 6}, []mouseRange{{1, 0, 7}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			painted, _ := markdown.Render(tc.source, tc.width, config.Default().Palette(), 0)
			rows := make([]rendered, len(painted))
			for i, row := range painted {
				rows[i] = rendered{Copy: row.Copy, Source: row.Source, Part: row.Part, Section: "body:" + row.Region}
			}
			snapshot, err := captureMouseRows(rows, tc.painted)
			if err != nil {
				t.Fatal(err)
			}
			for _, points := range [][2]mousePoint{{tc.from, tc.to}, {tc.to, tc.from}} {
				text, ranges := snapshot.selectText(points[0], points[1])
				if text != tc.want || !reflect.DeepEqual(ranges, tc.ranges) {
					t.Fatalf("selected %q at %+v, want %q at %+v", text, ranges, tc.want, tc.ranges)
				}
			}
		})
	}
}

func TestMouseCopyTranscriptAndRawDraft(t *testing.T) {
	a := fixture(t)
	a.Variables = variables.NewSnapshot([]variables.Entry{{Name: "VALUE", Value: "a\n\nb\n"}}, nil)
	a.Session.Messages = []session.Message{{Role: "user", Content: "hello"}, {Role: "assistant", Content: "wraith::VALUE", Thinking: "hidden"}}
	snapshot, err := captureMouseRows(a.transcript(40), 40)
	if err != nil {
		t.Fatal(err)
	}
	if text, _ := snapshot.selectText(mousePoint{-1, -1}, mousePoint{999, 999}); text != "hello\na\n\nb\n" {
		t.Fatalf("mixed messages and expanded line breaks: %q", text)
	}

	a.Session.Messages = nil
	a.busy = true
	a.partial = session.Message{Role: "assistant", Content: `wraith-tool {"tool":"extension","name":"request_command","arguments":{"command":"\t\u0001界é🙂 XYZ"}}`}
	draftsCommands(a).startDrafts(nil)
	show(a, a.partial.Content)
	var draft rendered
	for _, row := range a.transcript(20) {
		if row.Section == "draft-body" {
			draft = row
		}
	}
	if draft.Draft.attempt == nil {
		t.Fatal("actual streamed draft absent")
	}
	for _, tc := range []struct {
		width     int
		want      string
		rangeWant mouseRange
	}{
		{20, "\t\x01界", mouseRange{0, 8, 16}},
		{13, "\t", mouseRange{0, 8, 12}},
	} {
		snapshot, err := captureMouseRows([]rendered{draft}, tc.width)
		if err != nil {
			t.Fatal(err)
		}
		text, ranges := snapshot.selectText(mousePoint{0, 9}, mousePoint{0, 14})
		if text != tc.want || !reflect.DeepEqual(ranges, []mouseRange{tc.rangeWant}) {
			t.Fatalf("draft width %d: %q, %+v", tc.width, text, ranges)
		}
	}

	first, second := draft, draft
	first.Copy = []markdown.CopySpan{{Text: "a", Width: 1}}
	second.Copy = []markdown.CopySpan{{Text: "b", Width: 1}}
	second.Part++
	snapshot, err = captureMouseRows([]rendered{first, second}, 20)
	if err != nil {
		t.Fatal(err)
	}
	first.Copy[0].Text = "replaced"
	if text, _ := snapshot.selectText(mousePoint{}, mousePoint{1, 19}); text != "a\nb" {
		t.Fatalf("detached clipped draft identity: %q", text)
	}
}

func TestMouseCopyCaptureBounds(t *testing.T) {
	for _, tc := range []struct {
		name  string
		rows  []rendered
		width int
		fails bool
	}{
		{"rows exact", make([]rendered, mouseCopyRows), 1, false},
		{"rows over", make([]rendered, mouseCopyRows+1), 1, true},
		{"spans exact", []rendered{{Copy: make([]markdown.CopySpan, mouseCopySpans)}}, 1, false},
		{"spans over", []rendered{{Copy: make([]markdown.CopySpan, mouseCopySpans+1)}}, 1, true},
		{"bytes exact", []rendered{{Copy: []markdown.CopySpan{{Before: strings.Repeat(" ", mouseCopyBytes)}}}}, 1, false},
		{"bytes over", []rendered{{Copy: []markdown.CopySpan{{Before: strings.Repeat(" ", mouseCopyBytes+1)}}}}, 1, true},
		{"identity bytes", []rendered{{Section: "body", Draft: draftRef{field: strings.Repeat("f", mouseCopyBytes-3)}}}, 1, true},
		{"cells exact", []rendered{{Copy: []markdown.CopySpan{{Text: strings.Repeat("x", mouseCopyCells), Width: mouseCopyCells}}}}, mouseCopyCells, false},
		{"cells over", []rendered{{Copy: []markdown.CopySpan{{Width: mouseCopyCells}, {Width: 1}}}}, mouseCopyCells, true},
		{"negative geometry", []rendered{{Copy: []markdown.CopySpan{{Column: -1}}}}, 1, true},
		{"byte overflow", []rendered{{Copy: []markdown.CopySpan{{Start: int(^uint(0) >> 1), Text: "x"}}}}, 1, true},
		{"invalid width", nil, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := captureMouseRows(tc.rows, tc.width)
			if (err != nil) != tc.fails {
				t.Fatalf("capture error %v, want failure %t", err, tc.fails)
			}
		})
	}

	snapshot, err := captureMouseRows([]rendered{{Copy: []markdown.CopySpan{{Text: "́", Width: 0}}}, {Source: 1, Copy: []markdown.CopySpan{{}}}}, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot.rows[0].spans) != 0 || len(snapshot.rows[1].spans) != 1 {
		t.Fatal("nonempty zero-cell cluster became selectable or true empty line disappeared")
	}
}
