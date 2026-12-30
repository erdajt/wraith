package ui

import (
	"reflect"
	"strings"
	"testing"

	"github.com/erdajt/wraith/internal/session"
)

func TestMentionTraversalSharesEligibleSourceSpans(t *testing.T) {
	content := "界 deadbeef, `12345678`, `task aabbccdd x`, `f00dcafe\n```text\nabcdef01\n```\n0123456789abcdef01234567 tail deadbeef"
	var found []string
	if !visitMentions(content, func(start, end int, id string) bool {
		found = append(found, content[start:end]+"="+id)
		return true
	}) {
		t.Fatal("complete traversal stopped early")
	}
	want := []string{"deadbeef=deadbeef", "`12345678`=12345678", "0123456789abcdef01234567=0123456789abcdef01234567", "deadbeef=deadbeef"}
	if !reflect.DeepEqual(found, want) {
		t.Fatalf("eligible source spans: %q", found)
	}

	calls := 0
	if visitMentions(strings.Repeat("deadbeef ", 10000), func(_, _ int, _ string) bool {
		calls++
		return calls < 2
	}) || calls != 2 {
		t.Fatal("bounded collector did not stop at its cap")
	}
}

func TestMentionNamesBudgetStopsAtEffectiveWinner(t *testing.T) {
	id := "deadbeef0123456789abcdef"
	messages := []session.Message{
		{Evidence: &session.Evidence{ID: id}},
		{Evidence: &session.Evidence{ID: id, Title: "first"}},
		{Evidence: &session.Evidence{ID: id, Title: strings.Repeat("x", mouseCopyBytes+1)}},
		{Evidence: &session.Evidence{ID: "12345678", Command: strings.Repeat("x", mouseCopyBytes+1)}},
	}
	for _, test := range []struct {
		name           string
		bytes, entries int
		ok             bool
	}{
		{"exact", 2*len(id) + len("first"), 2, true},
		{"short bytes", 2*len(id) + len("first") - 1, 2, false},
		{"short entries", mouseCopyBytes, 1, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			budget := &mentionBudget{bytes: test.bytes, entries: test.entries}
			names, ok := mentionNames(messages, map[string]bool{"deadbeef": true}, budget)
			if ok != test.ok || ok && names["deadbeef"] != (mentionName{text: "first", index: 1}) {
				t.Fatalf("bounded winner: %v, admitted=%t", names, ok)
			}
		})
	}

	messages[0].Evidence.Title = "earlier"
	names, ok := mentionNames(messages, map[string]bool{"deadbeef": true}, &mentionBudget{bytes: len(id) + len("earlier"), entries: 1})
	if !ok || names["deadbeef"] != (mentionName{text: "earlier", index: 0}) {
		t.Fatal("earlier nonempty contributor did not replace the winner")
	}
	if got := mentioned("deadbeef and `deadbeef`\n", (&jobNames{messages: messages}).of); got != "**earlier** `deadbeef` and `deadbeef`\n" {
		t.Fatalf("renderer lost shared winner, duplicate or trailing newline: %q", got)
	}
}
