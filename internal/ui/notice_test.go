package ui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/session"
)

// TestNoticesAreNotUserMessages covers what the workspace does with rows wraith wrote itself.
func TestNoticesAreNotUserMessages(t *testing.T) {
	a := fixture(t)
	evidence := session.Evidence{ID: session.ID(), Kind: "result", Command: "id", Status: "done", Output: "uid=1000"}
	saved := session.Message{Role: "user", Content: "command result saved by an older build", Evidence: &evidence}
	a.Session.Messages = []session.Message{
		{Role: "user", Content: "who am i"},
		{Role: "assistant", Content: "checking"},
		evidence.Message(),
		saved,
		{Role: "notice", Content: "terminal \"scratch\" snapshot:\npane text"},
	}
	if !a.Session.Messages[4].Notice() {
		t.Fatal("terminal snapshot is not a notice")
	}

	a.Update(tea.WindowSizeMsg{Width: 100, Height: 80})
	if view := a.View(); strings.Count(view, "⎿") != 3 || strings.Count(view, "YOU") != 1 || !strings.Contains(view, `terminal "scratch" snapshot`) {
		t.Fatalf("transcript drew %d notice rows and %d user messages", strings.Count(view, "⎿"), strings.Count(view, "YOU"))
	}
	if text := Export(a.Session); strings.Count(text, "\n## notice\n") != 2 || strings.Count(text, "\n## user\n") != 2 {
		t.Fatal("export lost the stored roles")
	}

	for index := 2; index < 5; index++ {
		a.notice, a.popup = "", nil
		a.selected = index
		if cmd := a.editResponse(); cmd != nil || a.editing || a.popup != nil || !strings.Contains(a.notice, "cannot be edited") {
			t.Fatalf("notice %d opened an editor or a fork: %s", index, a.notice)
		}
		if cmd := a.confirmFork(index); cmd != nil || len(a.Session.Messages) != 5 || !strings.Contains(a.notice, "no longer available") {
			t.Fatalf("notice %d was forked: %s", index, a.notice)
		}
	}

	a.selected = 0
	if a.editResponse(); a.popup == nil || a.popup.Kind != "fork" {
		t.Fatal("a user message no longer offers a fork")
	}
}
