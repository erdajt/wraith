package ui

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/session"
)

func TestMouseWheelHoldsOnlyThePointedPane(t *testing.T) {
	for _, focus := range []string{"prompt", "chat"} {
		t.Run(focus, func(t *testing.T) {
			a := long(t)
			var text strings.Builder
			for i := 0; i < 120; i++ {
				fmt.Fprintf(&text, "source %03d\n", i)
			}
			a.Session.Messages[1].Content = text.String()
			a.windowAction("v")
			a.focus = focus
			a.Prompt.Set("keep unsent draft")
			a.Prompt.Pending, a.Prompt.Count, a.Prompt.OperatorCount = "d", "2", "3"
			a.chatCount, a.chatMotionPending, a.chatMotionCount = "3", "y", "2"
			a.View()
			place := a.windowPlaces()[0]
			view := a.windows[place.id]
			other := *a.windows[a.windowID]
			start := view.offset
			a.Update(tea.MouseMsg{X: place.x + 3, Y: place.y + 2, Button: tea.MouseButtonWheelUp})
			screen := ansi.Strip(a.View())
			if view.offset != start-3 || view.follow || !view.jumpHold || a.focus != focus || a.windowID == place.id || a.Prompt.String() != "keep unsent draft" || !reflect.DeepEqual(other, *a.conversationView) {
				t.Fatal("wheel changed focus, draft, another pane or failed to hold its target")
			}
			want := "source 083"
			if got := strings.TrimSpace(ansi.Cut(strings.Split(screen, "\n")[place.y], place.x, place.x+place.width)); got != want {
				t.Fatalf("new first line was not painted: %q", got)
			}
			if a.Prompt.Pending != "d" || a.Prompt.Count != "2" || a.Prompt.OperatorCount != "3" {
				t.Fatal("wheel changed pending prompt input")
			}

			held := view.offset
			a.Session.Messages = append(a.Session.Messages, session.Message{Role: "assistant", Content: "new streamed answer"})
			screen = ansi.Strip(a.View())
			if view.offset != held || !view.unseen || strings.TrimSpace(ansi.Cut(strings.Split(screen, "\n")[place.y], place.x, place.x+place.width)) != want {
				t.Fatal("incoming text displaced an explicitly scrolled pane")
			}
			a.Config.Appearance.MouseScrollLines = 1
			a.Update(tea.MouseMsg{X: place.x + 3, Y: place.y + 2, Button: tea.MouseButtonWheelDown})
			a.View()
			if view.offset != held+1 {
				t.Fatal("configured wheel step was ignored")
			}

			a.Config.Appearance.MouseScrollLines = 20
			for i := 0; i < 10; i++ {
				a.Update(tea.MouseMsg{X: place.x + 3, Y: place.y + 2, Button: tea.MouseButtonWheelUp})
			}
			if view.offset != 0 {
				t.Fatal("wheel did not clamp at the beginning")
			}
			for i := 0; i < 10; i++ {
				a.Update(tea.MouseMsg{X: place.x + 3, Y: place.y + 2, Button: tea.MouseButtonWheelDown})
			}
			if !view.follow || view.jumpHold || view.unseen {
				t.Fatal("returning to the tail did not restore following")
			}
			screen = grow(a)
			var pane strings.Builder
			for _, line := range strings.Split(screen, "\n")[place.y : place.y+place.height] {
				pane.WriteString(ansi.Cut(line, place.x, place.x+place.width))
			}
			if view.offset != len(view.rows)-place.height || !strings.Contains(pane.String(), "new") {
				t.Fatal("tail did not follow incoming text")
			}
		})
	}
}

func TestMouseWheelPreservesSelectionAndIgnoresCovers(t *testing.T) {
	a := long(t)
	a.focus = "chat"
	a.ensureChatCursor()
	a.visualMode, a.visualRow, a.visualColumn, a.chatColumn = "visual", a.chatCursor, 2, 2
	a.View()
	place := a.windowPlaces()[0]
	anchor := a.visualRow
	a.Update(tea.MouseMsg{X: place.x + 3, Y: place.y + 2, Button: tea.MouseButtonWheelUp})
	a.View()
	if a.visualRow != anchor || a.visualColumn != 2 || a.chatColumn != 2 || a.visualMode != "visual" || a.chatCursor >= a.offset+place.height {
		t.Fatalf("wheel lost the visual anchor or cursor: anchor=%d/%d columns=%d/%d mode=%s cursor=%d offset=%d height=%d", anchor, a.visualRow, a.visualColumn, a.chatColumn, a.visualMode, a.chatCursor, a.offset, place.height)
	}
	a.Update(tea.MouseMsg{X: place.x + 3, Y: place.y + 2, Button: tea.MouseButtonWheelDown})
	a.View()
	if a.offset != len(a.rows)-place.height || a.follow || a.visualMode != "visual" {
		t.Fatal("returning to the tail lost the selection or resumed following through it")
	}

	for _, mode := range []string{"disabled", "popup", "editor", "completion", "small", "outside"} {
		t.Run(mode, func(t *testing.T) {
			a := long(t)
			place := a.windowPlaces()[0]
			x, y := place.x+3, place.y+2
			switch mode {
			case "disabled":
				a.Config.Appearance.Mouse = false
			case "popup":
				a.popup = &menu{Kind: "settings"}
			case "editor":
				a.editing = true
			case "completion":
				a.Prompt.Set("/set")
			case "small":
				a.height = 17
			case "outside":
				y = 0
			}
			before := *a.conversationView
			a.Update(tea.MouseMsg{X: x, Y: y, Button: tea.MouseButtonWheelUp})
			if !reflect.DeepEqual(before, *a.conversationView) {
				t.Fatal("wheel navigated beneath a disabled or covered input")
			}
		})
	}

	a = pluginFixture(t, "")
	a.width, a.height = 120, 40
	a.Session.Messages = []session.Message{{Role: "assistant", Content: strings.Repeat("row\n", 100)}}
	native := a.conversationView
	buffer := surfaceFixture(t, a, false)
	id := surfaceWindowFixture(t, a, buffer.ID, false)
	window := a.windows[id].surface.window
	window.Kind, window.Area, window.Width, window.Height = "float", "screen", 20, 8
	if err := a.applySurfaceMutation(a.plugins, plugin.SurfaceMutation{Operation: "window.configure", ID: window.ID, Owner: window.Owner, Lease: a.plugins.Surfaces().OwnerLease(window.Owner), Expected: window.Revision, Window: &window}); err != nil {
		t.Fatal(err)
	}
	a.View()
	places := a.windowPlaces()
	place = places[len(places)-1]
	before := *native
	a.Update(tea.MouseMsg{X: place.x + 3, Y: place.y + 2, Button: tea.MouseButtonWheelUp})
	if !reflect.DeepEqual(before, *native) {
		t.Fatal("wheel passed through a plugin float")
	}
}

func TestMouseWheelOnShortConversation(t *testing.T) {
	for _, messages := range [][]session.Message{nil, {{Role: "user", Content: "short"}}} {
		a := fixture(t)
		a.width, a.height = 100, 30
		a.Session.Messages = messages
		a.View()
		place := a.windowPlaces()[0]
		for _, button := range []tea.MouseButton{tea.MouseButtonWheelUp, tea.MouseButtonWheelDown} {
			a.Update(tea.MouseMsg{X: place.x + 3, Y: place.y + 2, Button: button})
			a.View()
			if a.offset != 0 || a.jumpHold {
				t.Fatal("short conversation acquired an invalid viewport")
			}
		}
	}
}
