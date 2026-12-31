package ui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/config/configtest"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/terminal"
)

func TestLayoutsStayInsideTerminalAndStripControlPayloads(t *testing.T) {
	a := fixture(t)
	a.Session.Messages = []session.Message{{Role: "assistant", Content: "\x1b]52;c;secret\a\x1b[2Jvisible evidence\n```sh\nprintf test\n```"}}
	a.Prompt.Set("界 draft\nnext line")
	a.notice = "status\nwith a line break"

	for theme := range configtest.Palettes() {
		for _, size := range [][2]int{{50, 18}, {80, 24}, {120, 40}} {
			a.Config.Theme = theme
			a.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})

			for _, layout := range []string{"chat", "shell", "menu"} {
				dropShells(a)
				a.popup = nil

				switch layout {
				case "shell":
					_, shell := shellFixture(a, "scratch", terminal.NewScreen(20, 6, 10))
					shell.Screen.Feed([]byte("$ ready"))
				case "menu":
					a.popup = &menu{Title: "settings", Items: []item{{Label: "multi\nline"}}}
				}

				view := a.View()
				rows := strings.Split(view, "\n")
				if len(rows) != size[1] {
					t.Fatalf("%s/%s: %d rows, want %d", theme, layout, len(rows), size[1])
				}

				for i, row := range rows {
					if width := ansi.StringWidth(row); width != size[0] {
						t.Fatalf("%s/%s row %d: width %d, want %d", theme, layout, i, width, size[0])
					}
				}

				if strings.Contains(view, "\x1b]52") || strings.Contains(view, "\x1b[2J") {
					t.Fatal("model control sequence reached host terminal")
				}
			}
		}
	}
}

func TestScrollUpStartsAtVisibleBottom(t *testing.T) {
	a := fixture(t)
	a.focus = "chat"
	a.Session.Messages = []session.Message{{Role: "assistant", Content: strings.Repeat("evidence\n", 100)}}
	bottom := len(a.transcript(a.mainWidth()-5)) - a.bodyHeight()
	a.key(key("k"))

	if a.offset != bottom-1 {
		t.Fatalf("scroll jumped away from visible content: %d, want %d", a.offset, bottom-1)
	}

	for range 200 {
		a.key(key("j"))
	}

	a.key(key("k"))

	if a.chatCursor != len(a.transcript(a.mainWidth()-5))-2 || a.offset != bottom {
		t.Fatal("cursor overshoot accumulated past the end")
	}
}

func TestThemedRowsRetainBackgroundAcrossNestedStyles(t *testing.T) {
	a := fixture(t)
	a.Prompt.Set("draft")
	a.popup = &menu{Title: "installed models", Items: []item{{Label: "local-model", Detail: "7 gb"}}}

	for theme, p := range configtest.Palettes() {
		a.Config.Theme = theme
		screen := terminal.NewScreen(a.width, a.height, 0)
		screen.Feed([]byte("\x1b[3m" + strings.ReplaceAll(a.View(), "\n", "\r\n")))

		for y, row := range screen.Cells {
			for x, cell := range row {
				expected := color(p.BG, true)
				if x == 6 && y == a.height-2 {
					expected = color(p.Accent, true)
				}

				if cell.Style.BG != expected || cell.Style.Italic {
					t.Fatalf("%s cell %d,%d leaked host style: %+v", theme, x, y, cell.Style)
				}
			}
		}

		if screen.Cells[a.height-2][1].Text != "d" || screen.Cells[a.height-1][a.width-1].Text != "─" {
			t.Fatal("prompt rules are not aligned with the physical bottom edges")
		}
	}
}

func TestInheritedPaneKeepsDefaultBackground(t *testing.T) {
	a := fixture(t)
	shellFixture(a, "scratch", terminal.NewScreen(20, 6, 10))
	screen := terminal.NewScreen(a.width, a.height, 0)
	screen.Feed([]byte(strings.ReplaceAll(a.View(), "\n", "\r\n")))
	place := a.windowPlaces()[len(a.windowPlaces())-1]
	x, y := place.x, place.y
	if screen.Cells[y+1][x+1].Style.BG != "" {
		t.Fatal("inherited shell lost its host background")
	}

	if screen.Cells[0][0].Style.BG == "" {
		t.Fatal("app background became transparent with the shell")
	}
}

func TestInheritedAppBackgroundUsesTerminalDefault(t *testing.T) {
	a := fixture(t)
	a.Config.Appearance.Background = "inherit"
	view := a.View()
	screen := terminal.NewScreen(a.width, a.height, 0)
	screen.Feed([]byte(strings.ReplaceAll(view, "\n", "\r\n")))

	for y, row := range screen.Cells {
		for x, cell := range row {
			if x == 1 && y == a.height-2 {
				continue
			}

			if cell.Style.BG != "" {
				t.Fatalf("transparent cell %d,%d painted a background", x, y)
			}
		}
	}

	if !strings.Contains(view, "49m") {
		t.Fatal("terminal default background missing")
	}
}
