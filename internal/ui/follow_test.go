package ui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/session"
)

// long gives a conversation more rows than a window shows and draws it once.
func long(t *testing.T) *App {
	t.Helper()
	a := fixture(t)
	a.width, a.height = 120, 40
	a.Session.Messages = []session.Message{{Role: "user", Content: "start"}, {Role: "assistant", Content: strings.Repeat("old\n", 120)}}
	a.View()
	return a
}

// grow adds a reply and draws the screen.
func grow(a *App) string {
	a.Session.Messages = append(a.Session.Messages, session.Message{Role: "assistant", Content: strings.Repeat("new\n", 30)})
	return ansi.Strip(a.View())
}

// up scrolls the window with the cursor to the start of the conversation.
func up(a *App) {
	a.focus = "chat"
	a.ensureChatCursor()
	a.chatCursor = 0
	a.revealCursor(len(a.rows))
}

func TestAWindowWithoutTheCursorGoesDownWithTheConversation(t *testing.T) {
	a := long(t)
	up(a)
	a.focus = "prompt"
	if a.follow {
		t.Fatal("the window was not scrolled up")
	}
	if screen := grow(a); !a.follow || strings.Contains(screen, "↓ new") {
		t.Fatal("the only window did not go down with the reply while the cursor was in the prompt")
	}
}

func TestAWindowWithTheCursorKeepsItsPlaceAndSaysThereIsMore(t *testing.T) {
	a := long(t)
	up(a)
	screen := grow(a)
	if a.follow || a.offset != 0 || !strings.Contains(screen, "↓ new response") {
		t.Fatalf("the window under the cursor moved or does not say there is more: follow=%v offset=%d", a.follow, a.offset)
	}
	label, x, y := a.unseenMark(a.windowPlaces()[0])
	a.mouse(tea.MouseMsg{X: x + 1, Y: y, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	if a.follow || a.offset != 0 {
		t.Fatal("press followed the new response before release")
	}
	a.mouse(tea.MouseMsg{X: x + 1, Y: y, Action: tea.MouseActionRelease, Button: tea.MouseButtonLeft})
	if screen = ansi.Strip(a.View()); label == "" || !a.follow || a.unseen || strings.Contains(screen, "↓ new") || a.chatCursor < a.offset {
		t.Fatalf("a click on the mark did not take the window to the end: follow=%v unseen=%v", a.follow, a.unseen)
	}

	up(a)
	grow(a)
	a.chatCursor = len(a.rows) - 1
	a.revealCursor(len(a.rows))
	if screen = ansi.Strip(a.View()); !a.follow || strings.Contains(screen, "↓ new") {
		t.Fatal("moving to the end by key did not take the mark away")
	}
	if grow(a); !a.follow || a.chatCursor < a.offset {
		t.Fatal("a window at the end did not go on with the reply under the cursor")
	}
}

func TestOfSplitWindowsTheOldestWithoutTheCursorGoesDown(t *testing.T) {
	for _, test := range []struct {
		name          string
		cursor        uint64
		first, second bool
	}{
		{"the cursor in the prompt", 0, true, false},
		{"the cursor in the oldest", 1, false, true},
		{"the cursor in the newest", 2, true, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			a := long(t)
			a.focus = "chat"
			a.windowAction("v")
			for _, id := range []uint64{1, 2} {
				a.focusWindow(id)
				up(a)
			}
			a.focus = "prompt"
			if test.cursor != 0 {
				a.focusWindow(test.cursor)
				a.focus = "chat"
			}
			a.View()
			grow(a)
			first, second := a.windows[1], a.windows[2]
			if first.follow != test.first || second.follow != test.second || first.unseen == test.first || second.unseen == test.second {
				t.Fatalf("first follows=%v marked=%v, second follows=%v marked=%v", first.follow, first.unseen, second.follow, second.unseen)
			}
		})
	}
	a := long(t)
	a.focus = "chat"
	a.windowAction("v")
	a.focusWindow(1)
	up(a)
	a.focus = "prompt"
	a.View()
	grow(a)
	if !a.windows[1].follow || !a.windows[2].follow || a.windows[1].unseen || a.windows[2].unseen {
		t.Fatal("the newest window at the end stopped going on, or the oldest stayed behind")
	}
}

// TestAWindowThatShowsTheEndFollowsWhateverLeftItThere follows after a yank at the end, which ends the selection
// without moving, and takes a click on the mark of a window that holds a selection to the end.
func TestAWindowThatShowsTheEndFollowsWhateverLeftItThere(t *testing.T) {
	a := long(t)
	a.focus = "chat"
	a.ensureChatCursor()
	a.chatCursor = len(a.rows) - 1
	a.revealCursor(len(a.rows))
	a.visualMode, a.visualRow = "v", a.chatCursor
	a.View()
	if a.follow {
		t.Fatal("a window with a selection follows")
	}
	a.visualMode = ""
	a.View()
	if screen := grow(a); !a.follow || strings.Contains(screen, "↓ new") {
		t.Fatal("a window at the end did not follow once its selection ended")
	}

	up(a)
	a.visualMode, a.visualRow = "v", 0
	a.focus = "prompt"
	grow(a)
	_, x, y := a.unseenMark(a.windowPlaces()[0])
	a.mouse(tea.MouseMsg{X: x + 1, Y: y, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	if a.follow || a.visualMode != "v" {
		t.Fatal("press cleared selection before release")
	}
	a.mouse(tea.MouseMsg{X: x + 1, Y: y, Action: tea.MouseActionRelease, Button: tea.MouseButtonLeft})
	if screen := ansi.Strip(a.View()); !a.follow || a.visualMode != "" || strings.Contains(screen, "↓ new") {
		t.Fatalf("a click on the mark left the window with its selection where it was: follow=%v", a.follow)
	}
}

// TestAWindowThatTakesTheCursorShowsIt splits from the prompt, where no window has a cursor: the new window has
// one on screen at once, as does the old one when the cursor moves there, and both go on with what is written.
func TestAWindowThatTakesTheCursorShowsIt(t *testing.T) {
	a := long(t)
	a.windowAction("v")
	for _, id := range []uint64{2, 1} {
		if id == 1 {
			a.windowAction("h")
		}
		a.View()
		view := a.windows[id]
		start := view.viewportStart(a.chatHeight())
		if a.windowID != id || a.focus != "chat" || view.chatCursor < start || view.chatCursor >= start+a.chatHeight() || !view.follow {
			t.Fatalf("window %d took the cursor at row %d of a view from %d, following %t", id, view.chatCursor, start, view.follow)
		}
	}
	grow(a)
	if !a.windows[1].follow || a.windows[1].chatCursor < a.windows[1].viewportStart(a.chatHeight()) {
		t.Fatal("the window with the cursor stopped going on with what is written, or left its cursor behind")
	}
}

func TestDraftFollowIgnoresUnchangedAndRemovedSources(t *testing.T) {
	a := long(t)
	draftsCommands(a).startDrafts(nil)
	d := a.drafts
	d.refresh("ordinary prose")
	if d.revision != 0 {
		t.Fatal("prose with no requests advanced source revision")
	}
	d.calls[0].seen = true
	d.calls[0].name.WriteString("request_command")
	d.calls[0].arguments.WriteString(`{"command":"printf first`)
	d.refresh("")
	a.View()
	up(a)
	for _, change := range []func(){
		func() {},
		func() { d.refresh("prose") },
		func() { a.endDrafts("generated", "prose") },
		func() { d.calls[0].seen = false; d.refresh("prose") },
		func() { draftsCommands(a).startDrafts(nil) },
		func() { a.drafts = nil },
	} {
		previous := d.revision
		change()
		a.View()
		if a.follow || a.offset != 0 || a.unseen {
			t.Fatal("unchanged or removed request moved or marked the viewport")
		}
		if d.calls[0].seen && d.revision != previous {
			t.Fatal("unchanged request advanced source revision")
		}
		if a.drafts == nil {
			if a.draftAttempt != nil || a.draftRevision != 0 {
				t.Fatal("removed stream remained in follow state")
			}
		} else if a.draftAttempt != a.drafts.attempt || a.draftRevision != a.drafts.revision {
			t.Fatal("follow state did not remember the latest attempt")
		}
	}
}

// TestAWindowAtTheEndForgetsItsOldCursor when the conversation goes on, so a page that closes later leaves it there.
func TestAWindowAtTheEndForgetsItsOldCursor(t *testing.T) {
	a := long(t)
	a.focus = "chat"
	a.ensureChatCursor()
	a.focus = "prompt"
	grow(a)
	grow(a)
	a.focus = "chat"
	a.ensureChatCursor()
	if screen := ansi.Strip(a.View()); !a.follow || strings.Contains(screen, "old") {
		t.Fatalf("the window went back to %d of %d rows:\n%s", a.offset, len(a.rows), screen)
	}
}
