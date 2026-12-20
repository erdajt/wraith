package ui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/plugin"
)

func TestBottomPromptGrowsAndClicksOnlyVisibleCounts(t *testing.T) {
	a := fixture(t)
	a.width, a.height = 50, 18
	if g := a.geometry(); g.prompt.y != 15 || g.prompt.height != 3 || g.promptText.y != 16 || g.promptText.height != 1 {
		t.Fatal("empty prompt is not one editable row between the bottom rules")
	}
	a.Prompt.Set("one\ntwo\nthree\nfour\nfive\nsix\nseven\neight")
	for _, tt := range []struct{ cap, rows int }{{0, 6}, {100, 8}, {1, 1}} {
		a.Config.Appearance.PromptMaxLines = tt.cap
		if g := a.geometry(); g.promptText.height != tt.rows || g.prompt.y+g.prompt.height != 18 || g.body.height < 5 {
			t.Fatalf("cap %d: %+v", tt.cap, g)
		}
	}
	a.Config.Appearance.PromptMaxLines = 2
	a.Prompt.Mode, a.Prompt.Anchor, a.Prompt.Register = "visual", 4, []rune("kept register")
	text, position := a.Prompt.String(), a.Prompt.Pos
	rows := strings.Split(ansi.Strip(a.View()), "\n")
	if !strings.HasPrefix(rows[15], " seven") || !strings.HasSuffix(rows[15], "↑6 ") || !strings.HasPrefix(rows[16], " eight") {
		t.Fatalf("bottom rows: %q", rows[15:])
	}
	a.Update(tea.MouseMsg{X: 48, Y: 15, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
	rows = strings.Split(ansi.Strip(a.View()), "\n")
	if !strings.HasPrefix(rows[15], " one") || !strings.HasPrefix(rows[16], " two") || !strings.HasSuffix(rows[16], "↓6 ") {
		t.Fatalf("top rows after click: %q", rows[15:])
	}
	a.Update(tea.MouseMsg{X: 48, Y: 16, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
	if a.geometry().input.start != 6 || a.Prompt.String() != text || a.Prompt.Pos != position || a.focus != "prompt" || a.Prompt.Mode != "visual" || a.Prompt.Anchor != 4 || string(a.Prompt.Register) != "kept register" {
		t.Fatal("arrow did not scroll only the viewport")
	}
	a.Config.Appearance.PromptMaxLines, a.Prompt.Pos = 1, 8
	a.promptScroll = promptScroll{}
	rows = strings.Split(ansi.Strip(a.View()), "\n")
	if !strings.HasPrefix(rows[16], " three") || !strings.HasSuffix(rows[16], "↑2 ↓5 ") {
		t.Fatalf("single row lost one direction: %q", rows[16])
	}
	a.runAction("prompt.scroll_top", "")
	if a.geometry().input.start != 0 {
		t.Fatal("named top action did not scroll")
	}
	a.runAction("prompt.scroll_bottom", "")
	if a.geometry().input.start != 7 {
		t.Fatal("named bottom action did not scroll")
	}
}

func TestStalePromptArrowDoesNotClickNewlyExposedConversation(t *testing.T) {
	for _, floating := range []bool{false, true} {
		a := pluginFixture(t, "")
		a.Config.Appearance.PromptMaxLines = 6
		a.Prompt.Set(strings.Repeat("line\n", 200))
		a.View()
		c := a.promptFrame.controls[0]
		a.Config.Appearance.PromptMaxLines = 1
		if floating {
			buffer := surfaceFixture(t, a, false)
			id := surfaceWindowFixture(t, a, buffer.ID, false)
			window := a.windows[id].surface.window
			window.Kind, window.Area, window.Position = "float", "screen", ""
			window.Width, window.Height, window.Column, window.Row = 3, 3, a.width-3, c.y
			if err := a.applySurfaceMutation(a.plugins, plugin.SurfaceMutation{Operation: "window.configure", ID: window.ID, Owner: window.Owner, Lease: a.plugins.Surfaces().OwnerLease(window.Owner), Expected: window.Revision, Window: &window}); err != nil {
				t.Fatal(err)
			}
		}
		a.mouse(tea.MouseMsg{X: c.x, Y: c.y, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
		if a.focus != "prompt" || a.promptScroll.edge != 0 {
			t.Fatal("stale arrow fell through into the newly exposed conversation")
		}
	}
}

func TestPromptControlRequiresBothRenderedAndCurrentVisibility(t *testing.T) {
	a := pluginFixture(t, "")
	a.Config.Appearance.PromptMaxLines = 2
	a.Prompt.Set("one\ntwo\nthree\nfour")
	a.View()
	c := a.promptFrame.controls[0]
	buffer := surfaceFixture(t, a, false)
	id := surfaceWindowFixture(t, a, buffer.ID, false)
	window := a.windows[id].surface.window
	window.Kind, window.Area, window.Position = "float", "screen", ""
	window.Width, window.Height, window.Column, window.Row = 5, 3, a.width-5, a.height-3
	if err := a.applySurfaceMutation(a.plugins, plugin.SurfaceMutation{Operation: "window.configure", ID: window.ID, Owner: window.Owner, Lease: a.plugins.Surfaces().OwnerLease(window.Owner), Expected: window.Revision, Window: &window}); err != nil {
		t.Fatal(err)
	}
	click := tea.MouseMsg{X: c.x, Y: c.y, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress}
	a.mouse(click)
	if a.promptScroll.edge != 0 {
		t.Fatal("new float did not cover previously visible arrow")
	}
	a.View()
	if a.promptFrame.controls[0].width != 0 {
		t.Fatal("covered arrow retained a rendered hit range")
	}
	a.focusWindow(id)
	a.windowAction("c")
	a.focus = "prompt"
	a.mouse(click)
	if a.promptScroll.edge != 0 {
		t.Fatal("closing float revived an arrow before a fresh frame")
	}
	a.View()
	a.mouse(click)
	if a.promptScroll.edge != -1 {
		t.Fatal("fresh visible arrow was not clickable")
	}
}

func TestPromptArrowsRejectStaleAndCoveredFrames(t *testing.T) {
	for name, change := range map[string]func(*App){
		"border":      func(a *App) { a.Config.Appearance.PromptBorder = false },
		"footer":      func(a *App) { regionFixture(t, a, "config", plugin.SurfaceRegion{Slot: "footer"}) },
		"cap":         func(a *App) { a.Config.Appearance.PromptMaxLines = 1 },
		"resize":      func(a *App) { a.width++ },
		"text":        func(a *App) { a.Prompt.Text[0] = 'O' },
		"owner":       func(a *App) { c := *a.shown; a.shown = &c; a.conversation = &c },
		"mouse off":   func(a *App) { a.Config.Appearance.Mouse = false },
		"menu":        func(a *App) { a.popup = &menu{} },
		"editor":      func(a *App) { a.editing = true },
		"replacement": func(a *App) { regionFixture(t, a, "config", plugin.SurfaceRegion{Slot: "prompt"}) },
	} {
		t.Run(name, func(t *testing.T) {
			a := pluginFixture(t, "")
			a.Config.Appearance.PromptMaxLines = 2
			a.Prompt.Set("one\ntwo\nthree\nfour")
			a.View()
			control := a.promptFrame.controls[0]
			if control.width == 0 {
				t.Fatal("fixture has no visible upper control")
			}
			change(a)
			a.mouse(tea.MouseMsg{X: control.x, Y: control.y, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
			if a.promptScroll.edge != 0 {
				t.Fatal("stale or covered click scrolled the prompt")
			}
		})
	}
}

func TestPromptReplacementPreservesBlankRowsAndRestoresDraft(t *testing.T) {
	a := pluginFixture(t, "")
	a.Config.Appearance.PromptMaxLines = 3
	a.Prompt.Set("one\ntwo\nthree\nfour")
	a.scrollPrompt(-1)
	regionFixture(t, a, "config", plugin.SurfaceRegion{Slot: "prompt", Lines: []string{"custom", "", "last", ""}})
	rows := strings.Split(ansi.Strip(a.View()), "\n")
	if a.geometry().promptText.height != 3 || strings.Trim(rows[a.height-3], " ") != "" || !strings.HasPrefix(rows[a.height-2], " last") || a.promptFrame.controls != ([2]promptControl{}) {
		t.Fatal("replacement lost published positions or kept native arrows")
	}
	a.plugins.Surfaces().RevokeOwner("config")
	a.reconcileSurfaces()
	rows = strings.Split(ansi.Strip(a.View()), "\n")
	if !strings.HasPrefix(rows[a.height-4], " one") || !strings.HasSuffix(rows[a.height-2], "↓1 ") {
		t.Fatal("unload did not restore the chosen native viewport")
	}
	regionFixture(t, a, "core", plugin.SurfaceRegion{Slot: "prompt"})
	rows = strings.Split(ansi.Strip(a.View()), "\n")
	if a.geometry().promptText.height != 1 || strings.Trim(rows[a.height-2], " ") != "" || a.promptFrame.controls != ([2]promptControl{}) {
		t.Fatal("zero-line owner did not reserve one blank row without native controls")
	}
}
