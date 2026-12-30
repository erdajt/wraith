package ui

import (
	"context"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// posed is a question that counts what was said to it.
func posed(a *App, owner string, said *[]string) *question {
	q := &question{owner: owner, label: owner, settled: []string{"yes"}}
	q.open = func() tea.Cmd {
		a.popup = &menu{Kind: owner, Asks: q, Items: []item{{"yes", "yes", ""}, {"look", "view", ""}, {"no", "no", ""}}}
		return nil
	}
	q.answer = func(_ *menu, choice string) tea.Cmd { *said = append(*said, choice); return nil }
	q.decline = func() tea.Cmd { *said, a.popup = append(*said, "declined"), nil; return nil }
	return q
}

// TestAQuestionIsClosedOnlyByItsOwner covers one that is held, its dialog and a preview opened from that.
func TestAQuestionIsClosedOnlyByItsOwner(t *testing.T) {
	a := fixture(t)
	var said []string
	for state, open := range map[string]func(*question){
		"held":    func(q *question) { a.held = q },
		"open":    func(q *question) { q.open() },
		"preview": func(q *question) { q.open(); a.showPreview("a-preview", "", "text") },
	} {
		open(posed(a, "mine", &said))
		if a.closeQuestion("yours"); a.held == nil && a.popup == nil {
			t.Fatalf("%s: another owner closed the question", state)
		}
		if a.closeQuestion("mine"); a.held != nil || a.popup != nil {
			t.Fatalf("%s: the question outlived its owner", state)
		}
	}
	if len(said) != 0 {
		t.Fatalf("closing a question answered it: %q", said)
	}
}

// TestAnAnswerWaitsForFileHistoryAndLookingDoesNot keeps the dialog in both cases, and lets the user decline.
func TestAnAnswerWaitsForFileHistoryAndLookingDoesNot(t *testing.T) {
	a := fixture(t)
	var said []string
	posed(a, "mine", &said).open()
	a.historyWork = &historyOperation{}
	a.menuKey(key("y"))
	if a.popup == nil || len(said) != 0 || a.notice == "" {
		t.Fatalf("%q was said while file history is busy", said)
	}
	a.menuKey(key("j"))
	a.menuKey(key("enter"))
	if a.popup == nil || len(said) != 1 || said[0] != "view" {
		t.Fatalf("looking did not keep the dialog: %q", said)
	}
	a.menuKey(key("esc"))
	if a.popup != nil || len(said) != 2 || said[1] != "declined" {
		t.Fatalf("the question could not be declined: %q", said)
	}
	a.historyWork = nil
}

// TestAQuestionAboutRoomEndsWithTheTurn covers it held, and as the notes written over its dialog, which hide the
// activity of the conversation like the dialog itself.
func TestAQuestionAboutRoomEndsWithTheTurn(t *testing.T) {
	a := fixture(t)
	q := a.roomQuestion("compact?", item{"yes", "yes", ""}, item{"no", "no", ""})
	a.held = q
	if a.stopAgent("user"); a.held != nil {
		t.Fatal("a held question outlived the turn")
	}
	a.agentStopped = false
	q.open()
	if a.menuKey(tea.KeyMsg{Type: tea.KeyEsc}); a.popup != nil {
		t.Fatal("the question stayed after it was declined")
	}
	q.open()
	a.answerQuestion(a.popup, "notes")
	if a.busy = true; a.popup.Kind != "compact-notes" || a.workingStatus(true) {
		t.Fatal("the conversation looks busy behind the notes")
	}
	a.busy = false
}

// TestAPromptTakesAHeldQuestionAboutRoomAway starts a turn of its own, in which the question has no reason left.
func TestAPromptTakesAHeldQuestionAboutRoomAway(t *testing.T) {
	a := askingApp(t)
	seen := modelCalls(a, func(string) string { return "noted" })
	a.held = a.roomQuestion("compact?", item{"yes", "yes", ""}, item{"no", "no", ""})
	a.Prompt.Set("go on without it")
	runWorkspace(t, a, a.submit(), func(ctx context.Context, _ func(func() tea.Cmd)) error { return sent(ctx, seen, "go on without it") })
	if a.held != nil {
		t.Fatal("the question outlived its turn")
	}
}

// TestAWaitingRowThatSaysSomethingElseIsAnotherRow keeps a click meant for one request from another.
func TestAWaitingRowThatSaysSomethingElseIsAnotherRow(t *testing.T) {
	a := fixture(t)
	hit := mouseRowHit{source: mouseSource{message: -1, section: "waiting"}}
	a.held = &question{row: "read one.txt"}
	before := a.mouseRowStamp(hit)
	a.held = &question{row: "read two.txt"}
	if a.mouseRowStamp(hit) == before {
		t.Fatal("both rows look the same to the mouse")
	}
}
