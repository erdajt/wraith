package ui

import (
	"strings"
	"testing"

	"github.com/erdajt/wraith/internal/markdown"
	"github.com/erdajt/wraith/internal/session"
)

func TestConversationAnchorSurvivesRepeatedTextAndWideReflow(t *testing.T) {
	a := fixture(t)
	a.Session.Messages = []session.Message{{Role: "assistant", Content: "repeated\n" + strings.Repeat("界ab", 25) + "\nrepeated"}}
	lines := a.transcript(45)
	for i, row := range lines {
		if row.Section == "body" && row.Source == 1 && row.Cell > 0 {
			a.chatCursor, a.chatColumn, a.offset = i, 4, i
			break
		}
	}
	a.follow = false
	want := anchorAt(lines, a.chatCursor, a.chatColumn)
	a.visualMode, a.visualRow, a.visualColumn = "visual", a.chatCursor, a.chatColumn
	a.transcript(18)
	got := anchorAt(a.rows, a.chatCursor, a.chatColumn)
	if got != want || a.visualRow != a.chatCursor || a.visualColumn != a.chatColumn {
		t.Fatalf("anchor changed across wrapping: %+v -> %+v", want, got)
	}
	a.transcript(90)
	if got := anchorAt(a.rows, a.chatCursor, a.chatColumn); got != want {
		t.Fatalf("anchor changed on expansion: %+v", got)
	}
}

func TestDraftAnchorsNeverMoveBetweenSources(t *testing.T) {
	ref := draftRef{attempt: new(draftAttempt), index: 1, native: true, field: "/body"}
	for _, spans := range []bool{false, true} {
		row := rendered{Draft: ref, Message: 2, Source: 3, Section: "draft", Text: "abcdefghij", Block: -1}
		if spans {
			row.Spans = []markdown.Span{{Column: 0, Width: 10, Field: 0, Cell: 0}}
		}
		old := []rendered{row}
		anchor := anchorAt(old, 0, 7)
		wrapped := []rendered{row, row}
		wrapped[0].Text, wrapped[1].Text, wrapped[1].Cell = "abcde", "fghij", 5
		if spans {
			wrapped[0].Spans = []markdown.Span{{Column: 0, Width: 5, Field: 0, Cell: 0}}
			wrapped[1].Spans = []markdown.Span{{Column: 0, Width: 5, Field: 0, Cell: 5}}
		}
		if at, col, found := anchor.locate(wrapped); !found || at != 1 || col != 2 {
			t.Fatalf("draft anchor lost during wrap: %d, %d, %t", at, col, found)
		}
		for _, changed := range []draftRef{
			{attempt: ref.attempt, index: 0, native: true, field: ref.field},
			{attempt: ref.attempt, index: ref.index, native: true, field: "arguments"},
			{attempt: ref.attempt, index: ref.index, field: ref.field},
			{attempt: new(draftAttempt), index: ref.index, native: true, field: ref.field},
			{},
		} {
			next := row
			next.Draft = changed
			if _, _, found := anchor.locate([]rendered{next}); found {
				t.Fatal("anchor matched a different draft identity")
			}
			view := &conversationView{rows: old, chatCursor: 0, chatColumn: 7, visualMode: "visual"}
			view.reflow([]rendered{next})
			if view.visualMode != "" {
				t.Fatal("selection survived source replacement")
			}
			if changed.attempt == nil {
				if _, _, found := anchorAt([]rendered{next}, 0, 7).locate(old); found {
					t.Fatal("ordinary anchor matched a new draft row")
				}
			}
		}
		other := row
		other.Draft.index = 0
		if at, _, found := anchor.locate([]rendered{other, row}); !found || at != 1 {
			t.Fatal("same source coordinates selected another call")
		}
	}
}

func TestConversationViewsRemainIndependentWhenThinkingChanges(t *testing.T) {
	a := fixture(t)
	a.Session.Messages = []session.Message{{Role: "assistant", Thinking: strings.Repeat("reasoning ", 40), Content: "first\nsecond\nthird"}}
	a.showThinking = false
	other := &conversationView{chatCursor: -1, search: "second", follow: true}
	lines := a.windowTranscript(other, 24, false)
	for i, row := range lines {
		if row.Section == "body" && row.Source == 1 {
			other.chatCursor, other.offset, other.follow = i, i, false
		}
	}
	want := anchorAt(lines, other.chatCursor, 0)
	a.showThinking = true
	a.windowTranscript(other, 24, false)
	if got := anchorAt(other.rows, other.chatCursor, 0); got != want {
		t.Fatalf("thinking expansion lost content: %+v -> %+v", want, got)
	}
	if other.search != "second" || a.search != "" || a.chatCursor != -1 {
		t.Fatal("view rendering changed another window's navigation")
	}
	a.Session.Messages = nil
	a.windowTranscript(other, 24, false)
	if other.chatCursor != 0 || other.offset != 0 {
		t.Fatal("empty buffer did not clamp navigation")
	}
}
