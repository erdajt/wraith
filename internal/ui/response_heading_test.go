package ui

import (
	"bytes"
	"reflect"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/terminal"
)

// TestOnlyTheBottomRowMovesWhileTheAssistantWorks and says what it does; headings, rows and a selection stay as they
// are.
func TestOnlyTheBottomRowMovesWhileTheAssistantWorks(t *testing.T) {
	for _, size := range []struct {
		width int
		split bool
	}{{100, false}, {100, true}, {50, true}} {
		a := fixture(t)
		a.width, a.height, a.follow = size.width, 40, false
		a.Session.Messages = []session.Message{
			{Role: "user", Content: "old question"}, {Role: "assistant", Content: "old answer"},
			{Role: "user", Content: "a界é🙂z"}, {Role: "assistant", Content: "starting"},
			{Role: "user", Content: "legacy receipt", Evidence: &session.Evidence{Kind: "result"}},
		}
		a.busy, a.agentStopped, a.phase = true, false, "responding"
		a.partial = session.Message{Role: "assistant", Content: "continuing"}
		a.Config.Clipboard = nil
		if size.split {
			a.windowAction("v")
		}
		a.focus, a.follow, a.chatCursor, a.selected = "chat", false, -1, 3
		original := a.Session.Clone()
		pointer := nativeRowPointer(t, a, "body", 2)
		pointer.X++
		release := mouseDrag(t, a, pointer, 3)
		canonical := append([]rendered(nil), a.transcript(45)...)

		bottom := a.geometry().noticeRow
		var previous []string
		for _, step := range []int{5, 9, 15} {
			a.frame = a.workingSince + step
			view := a.View()
			plain := ansi.Strip(view)
			if strings.Count(plain, "responding") != 1 || !strings.Contains(plain, workingText[0]+" WRAITH  02") || !strings.Contains(plain, workingText[0]+" WRAITH  04") {
				t.Fatalf("the activity stands elsewhere than in the bottom row: %s", plain)
			}
			rows := strings.Split(view, "\n")
			for y := range previous {
				if moved := rows[y] != previous[y]; moved != (y == bottom) {
					t.Fatalf("row %d of %d moved: %t", y, bottom, moved)
				}
			}
			previous = rows
			if !reflect.DeepEqual(canonical, a.windowTranscript(a.conversationView, 45, true)) || !reflect.DeepEqual(original.Messages, a.Session.Messages) {
				t.Fatal("painting changed canonical rows or session messages")
			}
			screen := terminal.NewScreen(a.width, a.height, 0)
			screen.Feed([]byte(strings.ReplaceAll(view, "\n", "\r\n")))
			if screen.Cells[pointer.Y][pointer.X].Style.BG != color(a.Config.Palette().Second, true) {
				t.Fatal("animation lost the body selection")
			}
		}
		a.Update(release)
		if string(a.Prompt.Register) != "界é🙂" {
			t.Fatalf("animation changed copied text: %q", string(a.Prompt.Register))
		}

		for i, row := range a.rows {
			if row.Section == "header" && row.Message == 3 {
				a.chatCursor, a.chatColumn, a.selected = i, 0, 3
			}
		}
		screen := terminal.NewScreen(a.width, a.height, 0)
		screen.Feed([]byte(strings.ReplaceAll(a.View(), "\n", "\r\n")))
		found := false
		for _, pane := range a.mouseFrame {
			for y, row := range pane.rows {
				if row.source.section == "header" && row.source.message == 3 && pane.place.id == a.windowID {
					found = true
					cell := screen.Cells[pane.place.y+y][pane.place.x+6]
					if cell.Text != "W" || cell.Style.FG != color(a.Config.Palette().Accent, false) || !cell.Style.Bold {
						t.Fatalf("selected assistant heading lost emphasis: %+v selected=%d focus=%s split=%t", cell, a.selected, a.focus, size.split)
					}
				}
			}
		}

		if !found {
			t.Fatal("selected assistant heading was not painted")
		}

		a.Config.Animations = false
		before := a.View()
		a.frame += 9
		if after := a.View(); before != after {
			t.Fatal("reduced motion did not freeze the bottom row")
		}
		for _, row := range canonical {
			if row.Section == "header" && len(row.Copy) != 0 {
				t.Fatal("header decoration entered canonical copy data")
			}
		}
	}
}

// TestResponseHeadingGraphicsArrivalKeepsPressedPrompt draws every heading with the picture that rests.
func TestResponseHeadingGraphicsArrivalKeepsPressedPrompt(t *testing.T) {
	t.Setenv("WRAITH_IMAGES", "1")
	a := fixture(t)
	a.width, a.height, a.busy, a.agentStopped = 100, 30, true, false
	a.Session.Messages = []session.Message{{Role: "user", Content: "old prompt"}, {Role: "assistant", Content: "old answer"}, {Role: "user", Content: "original prompt"}}
	a.partial, a.phase = session.Message{Role: "assistant", Content: "answer"}, "responding"
	pointer := nativeRowPointer(t, a, "body", 2)
	canonical := append([]rendered(nil), a.conversationView.rows...)
	hits := append([]mouseRowHit(nil), a.mouseFrame[0].rows...)
	a.Update(pointer)

	a.frame = a.workingSince + 7
	var sent bytes.Buffer
	a.pictures = &sent
	a.sendPictures()
	view := a.View()
	if sent.Len() == 0 || !a.picturesSent[workingImageBase] || !a.picturesSent[workingImageBase+a.workingFrame(true)] || !strings.Contains(view, "\U0010eeee") {
		t.Fatal("static and live pictures did not reach actual heading paint")
	}
	screen := terminal.NewScreen(a.width, a.height, 0)
	screen.Feed([]byte(strings.ReplaceAll(view, "\n", "\r\n")))
	found := 0
	for _, pane := range a.mouseFrame {
		for y, row := range pane.rows {
			if row.source.section != "header" || row.source.message != 1 && row.source.message != 3 {
				continue
			}
			pic := plugin.SurfaceImage{ID: workingImageBase, Columns: 3, Rows: 1}
			painted := strings.Split(view, "\n")[pane.place.y+y]
			cell := screen.Cells[pane.place.y+y][pane.place.x+2]
			if !strings.Contains(ansi.Strip(painted), pic.Lines()[0]) || cell.Style.FG != color(pic.Foreground(), false) {
				t.Fatal("assistant header did not paint the resting picture")
			}
			found++
		}
	}
	if found != 2 {
		t.Fatal("old and live assistant headers were not both painted")
	}
	if !reflect.DeepEqual(canonical, a.conversationView.rows) || !reflect.DeepEqual(hits, a.mouseFrame[0].rows) || a.mousePress == nil || a.mousePress.canceled {
		t.Fatal("graphics arrival changed canonical rows or press receipt")
	}
	pointer.Action = tea.MouseActionRelease
	a.Update(pointer)
	if a.popup == nil || a.popup.Kind != "fork" || a.popup.Fork.id != workspaceMessageID(a.Session, 2) {
		t.Fatal("graphics arrival lost the original edit target")
	}
}

// TestResponseHeadingFitsNarrowWidths without splitting its mark or a grapheme.
func TestResponseHeadingFitsNarrowWidths(t *testing.T) {
	a := fixture(t)
	for _, width := range []int{3, 4, 5, 8, 9, 12, 50} {
		text := messageHeading("界é界", session.Message{Role: "assistant"}, 2, false, width, workingText[0], a.Config.Palette())
		if ansi.StringWidth(text) > width || text != "" && !strings.HasPrefix(ansi.Strip(text), workingText[0]+" ") || strings.Contains(ansi.Strip(text), "e…") {
			t.Fatalf("width %d split the icon or grapheme: %q", width, text)
		}
	}
}
