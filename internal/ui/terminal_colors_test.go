package ui

import (
	"strings"
	"testing"

	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/terminal"
)

// TestTheTerminalsColorsDrawEverything on a dark and on a light terminal: no fixed color is written anywhere, and text
// on a color is drawn in ink.
func TestTheTerminalsColorsDrawEverything(t *testing.T) {
	t.Setenv("WRAITH_IMAGES", "1")
	a := fixture(t)
	a.Config.Theme = ""
	a.Config.Terminal.Background, a.Config.Terminal.Foreground = "theme", "theme"
	draw := func(what string) *terminal.Screen {
		t.Helper()
		view := a.View()
		if strings.Contains(view, "8;2;") || strings.Contains(view, "\x1b[m") || strings.Contains(view, ";;") {
			t.Fatalf("%s holds a fixed color or an empty one", what)
		}
		screen := terminal.NewScreen(a.width, a.height, 0)
		screen.Feed([]byte(strings.ReplaceAll(view, "\n", "\r\n")))
		return screen
	}

	draw("the welcome")
	for fade := range emblemFadeFrames {
		if lines := strings.Join(emblemLines(emblemIdle, 0, 40, fade, a.palette()), ""); strings.Contains(lines, "8;2;") {
			t.Fatal("the fading mark holds a fixed color")
		}
	}

	a.Session.Messages = []session.Message{{Role: "user", Content: "look at `this`"}, {Role: "assistant", Content: "# title\n\nfound **it** here\n\n```sh\nls\n```"}}
	var sent strings.Builder
	a.pictures = &sent
	a.sendPictures()
	if sent.Len() != 0 {
		t.Fatal("a picture was painted in colors only the terminal knows")
	}
	a.focus = "chat"
	a.key(key("k"))
	a.search = "found"
	screen := draw("the conversation")
	cursor, match := false, false
	for _, row := range screen.Cells {
		for _, cell := range row {
			cursor = cursor || cell.Style.BG == "46" && cell.Style.FG == "30"
			match = match || cell.Style.BG == "43" && cell.Style.FG == "30"
		}
	}
	if !cursor || !match {
		t.Fatalf("the cursor (%t) and a match (%t) are drawn in ink", cursor, match)
	}

	if hint := ink(a.palette().Muted, "hint"); strings.Contains(hint, "90") || !strings.Contains(cursorText(hint, 0, a.palette()), "22;30;46m") {
		t.Fatalf("muted text is drawn as %q", hint)
	}

	_, shell := shellFixture(a, "scratch", terminal.NewScreen(20, 6, 10))
	shell.Screen.Feed([]byte("$ ready"))
	draw("a shell")
	a.settingsMenu()
	draw("a menu")
	if status := a.statusSnapshot(); status["background"] != "inherit" || status["palette"].(map[string]any)["accent"] != "6" || status["palette"].(map[string]any)["muted"] != "default" {
		t.Fatalf("packages are told %v on %v", status["palette"], status["background"])
	}
}
