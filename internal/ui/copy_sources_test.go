package ui

import (
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/markdown"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/variables"
)

func TestTranscriptCopySourcesExcludeGeneratedAndHiddenText(t *testing.T) {
	a := fixture(t)
	a.Variables = variables.NewSnapshot([]variables.Entry{{Name: "VALUE", Value: "a\n\nb\n"}}, nil)
	a.Session.Summary = "memory"
	a.Session.Messages = []session.Message{
		{Role: "assistant", Content: "wraith::VALUE", Thinking: "hidden thought"},
		session.Evidence{Kind: "reply", Title: "generated title", Output: "one two three", Status: "completed"}.Message(),
	}
	a.queued = []string{"queued text"}
	a.toggleThinking(1)
	var sections, fragments []string
	for _, row := range a.transcript(12) {
		for _, span := range row.Copy {
			sections = append(sections, row.Section)
			fragments = append(fragments, span.Text)
		}
		if row.Section == "activity-detail" && len(row.Copy) > 0 && row.Copy[0].Column != 4 {
			t.Fatalf("detail gutter became copy source: %+v", row)
		}
		if row.Section == "body" && row.Source == 0 {
			want := map[string]int{"a": 0, "b": 3}
			if at, ok := want[ansi.Strip(row.Text)]; ok && (len(row.Copy) != 1 || row.Copy[0].Start != at) {
				t.Fatalf("expanded source offset: %+v", row)
			}
		}
	}
	if want := []string{"memory", "a", "", "b", "", "one two", "three", "queued text"}; !reflect.DeepEqual(fragments, want) {
		t.Fatalf("copy sources %q, want %q; sections %q", fragments, want, sections)
	}

	a.toggleThinking(0)
	var thought []string
	for _, row := range a.transcript(12) {
		if row.Section == "thinking" {
			for _, span := range row.Copy {
				thought = append(thought, span.Before+span.Text)
			}
		}
	}
	if strings.Join(thought, "") != "hidden thought" {
		t.Fatalf("expanded thinking copy source %q", thought)
	}
}

func TestDraftCopySourcesRetainRawVisibleBytes(t *testing.T) {
	for _, tc := range []struct {
		name, body, paint, copied string
		part, cells               int
	}{
		{"notation", "\t\x01界é🙂 XYZ", "    1 │     ^A界é🙂…", "\t\x01界é🙂", 0, 11},
		{"partial control", "abcdefghij\x01 z", "    1 │ abcdefghij^…", "abcdefghij", 0, 10},
		{"partial wide", "abcdefghij界 z", "    1 │ abcdefghij…", "abcdefghij", 0, 10},
		{"clipped tail", strings.Repeat("x", 4097), "    1 │ xxxxxxxxxxx…", "xxxxxxxxxxx", 1, 11},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := fixture(t)
			a.busy = true
			arguments, err := json.Marshal(map[string]string{"command": tc.body})
			if err != nil {
				t.Fatal(err)
			}
			a.partial = session.Message{Role: "assistant", Content: `wraith-tool {"tool":"extension","name":"request_command","arguments":` + string(arguments) + "}"}
			draftsCommands(a).startDrafts(nil)
			show(a, a.partial.Content)
			found := false
			for _, row := range a.transcript(20) {
				if row.Section == "draft-header" && len(row.Copy) > 0 {
					t.Fatal("preview header has copy source")
				}
				if row.Section != "draft-body" {
					continue
				}
				found = true
				want := markdown.CopySpan{Text: tc.copied, Offset: 10, Column: 8, Width: tc.cells}
				if ansi.Strip(row.Text) != tc.paint || row.Part != tc.part || len(row.Copy) != 1 || row.Copy[0] != want {
					t.Fatalf("preview row %+v, want paint %q, part %d, copy %+v", row, tc.paint, tc.part, want)
				}
			}
			if !found {
				t.Fatal("streamed command preview absent")
			}
		})
	}
}

func TestCopySourcesSurviveHostRewrap(t *testing.T) {
	a := fixture(t)
	a.Session.Messages = []session.Message{{Role: "user", Content: "abcde"}}
	var copied []markdown.CopySpan
	var painted []string
	for _, row := range a.transcript(2) {
		if row.Section == "body" {
			copied = append(copied, row.Copy...)
			painted = append(painted, ansi.Strip(row.Text))
		}
	}
	want := []markdown.CopySpan{{Text: "ab", Width: 2}, {Text: "cd", Start: 2, Width: 2}, {Text: "e", Start: 4, Width: 1}}
	if !reflect.DeepEqual(copied, want) || strings.Join(painted, "|") != "ab|cd|e" {
		t.Fatalf("host rewrap paint %q, copy %+v", painted, copied)
	}
}

func TestTableCopySourcesRetainExpandedLineBreaks(t *testing.T) {
	for _, width := range []int{7, 40} {
		t.Run(strconv.Itoa(width), func(t *testing.T) {
			a := fixture(t)
			a.Variables = variables.NewSnapshot([]variables.Entry{{Name: "VALUE", Value: "a\n\nb\n"}}, nil)
			a.Session.Messages = []session.Message{{Role: "assistant", Content: "| 界 | B |\n| --- | --- |\n| wraith::VALUE | z |"}}
			var copied []markdown.CopySpan
			var painted []string
			for _, row := range a.transcript(width) {
				if row.Section != "body:table" || row.Source != 2 {
					continue
				}
				for _, span := range row.Copy {
					if span.Field == 0 {
						copied = append(copied, span)
						painted = append(painted, ansi.Strip(row.Text))
					}
				}
			}
			offset, column, first, last := 5, 4, "界: a", ""
			if width == 40 {
				offset, column, first, last = 4, 2, "│ a", " │ z │"
			}
			want := []markdown.CopySpan{
				{Text: "a", Offset: offset, Column: column, Width: 1},
				{Before: "\n", Start: 2}, {Text: "b", Before: "\n", Start: 3, Width: 1}, {Before: "\n", Start: 5},
			}
			if !reflect.DeepEqual(copied, want) || !reflect.DeepEqual(painted, []string{first, "", "b", last}) {
				t.Fatalf("table width %d: paint %q, copy %+v, want %+v", width, painted, copied, want)
			}
		})
	}
}
