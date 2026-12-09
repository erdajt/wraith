package ui

import (
	"os"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/erdajt/wraith/internal/distribution"
	"github.com/erdajt/wraith/internal/plugin"
)

// statuslineApp attaches the distributed status line to an isolated ui fixture.
func statuslineApp(t *testing.T, options string) *App {
	t.Helper()
	directory := os.Getenv("WRAITH_STATUSLINE_SOURCE")
	if directory == "" {
		selected, err := distribution.Prepare(t.Context(), "statusline", t.TempDir(), 2)
		if err != nil {
			t.Fatal(err)
		}
		directory = selected.Path
	}
	a := pluginFixture(t, `require("wraith.statusline").setup(`+options+`)`, plugin.PackageRoot{Directory: directory, Namespaces: []string{"wraith.statusline"}})
	a.width, a.height = 120, 40
	return a
}

// told lets the workspace take a step, so extensions are told what has changed in its status.
func told(t *testing.T, a *App) {
	t.Helper()
	_, cmd := a.Update(nil)
	applyPluginEvents(t, a, cmd)
}

// footer is the row under the prompt, where the status line is drawn.
func footer(a *App) string {
	rows := strings.Split(ansi.Strip(a.View()), "\n")
	return strings.TrimRight(rows[a.height-2], " ")
}

// TestTheStatusLineSaysWhatTheWorkspaceIsDoing draws the line from the status the host gives, keeps it current
// as the mode, the agents and the context change, and fits a narrow screen by letting the middle go first.
func TestTheStatusLineSaysWhatTheWorkspaceIsDoing(t *testing.T) {
	t.Setenv("WRAITH_IMAGES", "0")
	a := statuslineApp(t, `{ separators = "plain" }`)
	a.Config.Execution.Mode = "manual"
	told(t, a)
	line := footer(a)
	if rows := strings.Split(ansi.Strip(a.View()), "\n"); !strings.Contains(rows[a.height-1], "/help help") {
		t.Fatalf("the row of keys of a user who wants tips did not move below the line: %q", rows[a.height-1])
	}
	for _, part := range []string{" INSERT  ⌂ main", "manual", "◉ ", "test-model", "% left"} {
		if !strings.Contains(line, part) {
			t.Fatalf("the line does not say %q: %q · %q", part, line, a.notice)
		}
	}
	if strings.Index(line, "INSERT") > strings.Index(line, "manual") || strings.Index(line, "manual") > strings.Index(line, "% left") {
		t.Fatalf("the sections are out of order: %q", line)
	}

	begin(t, a, conversationSpec{Prompt: "go", Label: "scout"})
	a.focus = "chat"
	told(t, a)
	if line = footer(a); !strings.Contains(line, " NORMAL ") || !strings.Contains(line, "agents 1/1") {
		t.Fatalf("the line did not follow the mode and the agents: %q", line)
	}

	a.width = 50
	told(t, a)
	if line = footer(a); ansi.StringWidth(line) > 50 || !strings.Contains(line, " NORMAL ") || !strings.Contains(line, "% left") || strings.Contains(line, "agents") {
		t.Fatalf("a narrow screen did not keep the ends of the line and drop the middle: %q", line)
	}
}

// TestTheStatusLineDrawsTheProvidersLogo places the provider's mark as a picture where the terminal draws
// pictures, and takes the sections and components the user names.
func TestTheStatusLineDrawsTheProvidersLogo(t *testing.T) {
	t.Setenv("WRAITH_IMAGES", "1")
	a := statuslineApp(t, `{ sections = { a = { "mode" }, b = {}, c = {}, x = {}, y = { "provider" }, z = { function(status) return "w" .. status.width end } } }`)
	told(t, a)
	images := a.plugins.Surfaces().Images()
	if len(images) != 1 || images[0].Columns != 2 || images[0].Rows != 1 {
		t.Fatalf("the provider's logo was not placed as a picture of two cells: %+v · %q", images, a.notice)
	}
	if screen := a.View(); !strings.Contains(screen, images[0].Lines()[0]) || !strings.Contains(ansi.Strip(screen), " w120 ") {
		t.Fatalf("the logo's cells or the user's own component are not on the line: %q", footer(a))
	}
	if line := footer(a); strings.Contains(line, "manual") || strings.Contains(line, "% left") {
		t.Fatalf("a section the user emptied is still drawn: %q", line)
	}
}
