package ui

import (
	"reflect"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/config"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/terminal"
)

func TestUserHighlightPreservesSourcesAndOverlayPriority(t *testing.T) {
	a := pluginFixture(t, `wraith.theme.register("custom", {
	bg = "#102030",
	fg = "#d8e4df",
	muted = "#788b87",
	accent = "#73f5bd",
	second = "#bb9aff",
	border = "#304050",
	warn = "#ffb86b",
})
wraith.theme.use("custom")
wraith.commands.create("shade", function(ctx)
	wraith.config.set("appearance.user_highlight", ctx.argument == "on")
end)`)
	a.width, a.height, a.follow = 50, 40, false
	a.Session.Model, a.Session.Provider = a.Config.Model, a.Config.Provider
	p := a.Config.Palette()
	a.Session.Messages = []session.Message{
		{Role: "user", Content: "alpha **bold** 界é " + strings.Repeat("wrapped ", 9) + "\n```go\nx := 1\n```"},
		{Role: "assistant", Content: "ordinary response"},
		{Role: "user", Content: "old notice", Evidence: &session.Evidence{Kind: "result", Command: "id", Status: "done"}},
	}
	original := a.Session.Clone()
	lines := a.transcript(a.width - 5)
	body := -1
	paint := func() *terminal.Screen {
		screen := terminal.NewScreen(a.width, a.height, 0)
		screen.Feed([]byte(strings.ReplaceAll(a.View(), "\n", "\r\n")))
		return screen
	}
	screen := paint()
	for i, line := range lines {
		want := "48;2;16;32;48"
		if line.Message == 0 && strings.HasPrefix(line.Section, "body") {
			want = "48;2;32;48;64"
			if body < 0 {
				body = i
			}
		}
		for _, x := range []int{0, 2, a.width - 1} {
			if cell := screen.Cells[a.geometry().body.y+i][x]; cell.Style.BG != want {
				t.Fatalf("row %d %s cell %d: %+v, want %s", i, line.Section, x, cell, want)
			}
		}
	}
	if body < 0 {
		t.Fatal("missing user body")
	}
	y := a.geometry().body.y + body
	if wide, bold := screen.Cells[y][13], screen.Cells[y][8]; wide.Text != "界" || wide.Width != 2 || wide.Style.BG != "48;2;32;48;64" || !bold.Style.Bold || bold.Style.FG != "38;2;216;228;223" || bold.Style.BG != "48;2;32;48;64" || screen.Cells[y][15].Text != "é" {
		t.Fatalf("Unicode/markdown style lost: wide=%+v bold=%+v combining=%+v", wide, bold, screen.Cells[y][15])
	}
	for _, mode := range []string{"search", "selection", "cursor", "overlap"} {
		a.search, a.visualMode, a.focus = "", "", "prompt"
		want := color(p.Warn, true)
		switch mode {
		case "search":
			a.search = "alpha"
		case "selection":
			a.visualMode, a.visualRow, a.visualColumn = "visual", body, 0
			a.chatCursor, a.chatColumn = body, 4
			want = color(p.Second, true)
		case "overlap":
			a.search, a.visualMode, a.visualRow, a.visualColumn = "alpha", "visual", body, 4
			a.focus, a.chatCursor, a.chatColumn = "chat", body, 0
			want = color(p.Accent, true)
		case "cursor":
			a.focus, a.chatCursor, a.chatColumn = "chat", body, 0
			want = color(p.Accent, true)
		}
		screen = paint()
		if mode == "overlap" && screen.Cells[y][3].Style.BG != color(p.Second, true) {
			t.Fatal("selection did not cover search beside cursor")
		}
		if screen.Cells[y][2].Style.BG != want || screen.Cells[y][a.width-1].Style.BG != "48;2;32;48;64" {
			t.Fatalf("%s overlay or row restoration lost", mode)
		}
	}
	a.focus, a.search, a.visualMode = "prompt", "", ""
	applyPluginEvents(t, a, a.runCommand("shade off"))
	if a.Config.Appearance.UserHighlight || paint().Cells[y][2].Style.BG != "48;2;16;32;48" {
		t.Fatal("Lua toggle did not remove shading")
	}
	if !reflect.DeepEqual(lines, a.transcript(a.width-5)) || !reflect.DeepEqual(original.Messages, a.Session.Messages) {
		t.Fatal("highlighting changed source rows or messages")
	}
	applyPluginEvents(t, a, a.runCommand("shade on"))
	if !a.Config.Appearance.UserHighlight || paint().Cells[y][2].Style.BG != "48;2;32;48;64" {
		t.Fatalf("Lua toggle did not restore shading: enabled=%t palette=%+v cell=%+v notice=%s", a.Config.Appearance.UserHighlight, a.Config.Palette(), paint().Cells[y][2], a.notice)
	}
}

// TestAMessageKeepsTheThemesBackground where no shade can be worked out from a palette.
func TestAMessageKeepsTheThemesBackground(t *testing.T) {
	a := fixture(t)
	a.Config.Themes["mixed"] = config.Palette{BG: "#010203", FG: "#fafbfc", Muted: "8", Accent: "6", Second: "5", Border: "8", Warn: "3"}
	a.Config.Theme = "mixed"
	a.Session.Messages = []session.Message{{Role: "user", Content: "hello there"}}
	screen := terminal.NewScreen(a.width, a.height, 0)
	screen.Feed([]byte(strings.ReplaceAll(a.View(), "\n", "\r\n")))
	for y, row := range screen.Lines(false, "", "") {
		if strings.Contains(ansi.Strip(row), "hello there") && screen.Cells[y][a.width-1].Style.BG != "48;2;1;2;3" {
			t.Fatalf("the row stands on %q", screen.Cells[y][a.width-1].Style.BG)
		}
	}
}
