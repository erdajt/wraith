package ui

import (
	"strings"
	"testing"

	"github.com/erdajt/wraith/internal/session"
)

// TestTheWordsOfTheUserKeepTheGoalAndTheLatest within what a package is given, however long the conversation is.
func TestTheWordsOfTheUserKeepTheGoalAndTheLatest(t *testing.T) {
	messages := []string{"goal: " + strings.Repeat("g", 5000)}
	for i := 0; i < 10; i++ {
		messages = append(messages, strings.Repeat(string(rune('a'+i)), 1500))
	}
	messages = append(messages, "the newest 界"+strings.Repeat("界", 1000))
	shown, skipped := excerpt(messages)
	total := 0
	for _, message := range shown {
		total += len(message)
	}
	if !strings.HasPrefix(shown[0], "goal: ggg") || !strings.HasSuffix(shown[0], " [cut here]") || len(shown[0]) > goalBytes+12 {
		t.Fatalf("the goal was lost or not bounded: %d bytes", len(shown[0]))
	}
	last := shown[len(shown)-1]
	if !strings.HasPrefix(last, "the newest 界") || !strings.HasSuffix(last, " [cut here]") || !strings.HasSuffix(strings.TrimSuffix(last, " [cut here]"), "界") {
		t.Fatalf("the newest message was lost or cut inside a character: %q", last[len(last)-24:])
	}
	if skipped == 0 || skipped+len(shown) != len(messages) || total > totalBytes+12*len(shown) {
		t.Fatalf("the middle was not left out to fit: shown=%d skipped=%d bytes=%d", len(shown), skipped, total)
	}
}

// TestNoPartOfAPrivateValueIsLeftWhereAMessageIsCut because it is hidden before the cut.
func TestNoPartOfAPrivateValueIsLeftWhereAMessageIsCut(t *testing.T) {
	a := fixture(t)
	a.environmentCommand("set TARGET=private.example", false)
	a.Session.Messages = []session.Message{{Role: "user", Content: strings.Repeat("g", goalBytes-7) + "private.example"}}
	if shown, _ := excerpt(a.userWords()); len(shown) != 1 || strings.Contains(shown[0], "priv") {
		t.Fatalf("the words end in %q", shown[0][goalBytes-20:])
	}
}
