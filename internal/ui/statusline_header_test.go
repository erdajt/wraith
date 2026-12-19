package ui

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/terminal"
)

func TestStatuslineOwnsCompactHeaderAndReleasesNativeFallback(t *testing.T) {
	a := statuslineApp(t, `{ logos = false, separators = "plain" }`, `wraith.commands.create("unload-line", function()
	wraith.plugins.unload("wraith.statusline")
end)`)
	a.Session.Title, a.Session.Model, a.connected = "review title", "distinct-model", true
	told(t, a)
	row := strings.Split(ansi.Strip(a.View()), "\n")[0]
	if !strings.Contains(row, "W R A I T H") || !strings.Contains(row, "review title") || strings.Contains(row, "distinct-model") || strings.Contains(row, a.Session.ID[:8]) || !strings.Contains(footer(a), "distinct-model") {
		t.Fatalf("default header/footer: %q / %q", row, footer(a))
	}
	if _, ok := a.surfaceRegion("header"); !ok {
		t.Fatal("statusline did not claim the full header")
	}
	a.busy, a.agentStopped = true, false
	a.Session.Messages = []session.Message{{Role: "user", Content: "keep working"}}
	told(t, a)
	if region, native := a.contextRegion(); native || len(region.Links) != 1 {
		t.Fatal("working plugin did not own context before unload")
	}
	applyPluginEvents(t, a, a.runCommand("unload-line"))
	if _, owned := a.surfaceRegion("context"); owned {
		t.Fatal("unload retained plugin context ownership")
	}
	if region, native := a.contextRegion(); !native || region.Lines[0] != " › keep working" || region.Links[0].Argument != workspaceMessageID(a.Session, 0) {
		t.Fatal("unload did not restore current native source")
	}
	a.Prompt.Mode = "normal"
	told(t, a)
	if row = strings.Split(ansi.Strip(a.View()), "\n")[0]; !strings.Contains(row, "distinct-model") || a.geometry().footerRow != -1 {
		t.Fatalf("unload lost native model or retained footer: %q", row)
	}
}

func TestStatuslineNarrowHeaderRetainsTitleAndStyledCornerSpans(t *testing.T) {
	a := statuslineApp(t, `{
	logos = false,
	corner = {
		function()
			return "\t界", { foreground = "warn", bold = true }, "\nrest", { "é\194\133", { foreground = "accent" } }
		end,
		"id",
	},
}`)
	a.Config.Providers["unit"] = a.Config.Providers[a.Config.Provider]
	a.Config.Provider, a.connected = "unit", true
	told(t, a)
	region, ok := a.surfaceRegion("header")
	want := " ◈ W R A I T H  unit ·  界 resté · " + a.Session.ID[:8]
	if !ok || len(region.Lines) != 1 || region.Lines[0] != want {
		t.Fatalf("custom parts: %+v; notice %s", region, a.notice)
	}
	found := false
	for _, span := range region.Spans {
		if span.Style.Bold && span.Style.Foreground == "warn" {
			found = span.Start.Line == 0 && span.End.Line == 0 && span.Start.Column == 23 && span.End.Column == 25
		}
		if span.Start.Line != 0 || span.End.Line != 0 || span.End.Column > utf8.RuneCountInString(want) {
			t.Fatalf("span escaped the single header row: %+v", span)
		}
	}
	if len(region.Spans) != 9 || region.Spans[5].Start.Column != 25 || region.Spans[5].End.Column != 30 || region.Spans[6].Start.Column != 30 || region.Spans[6].End.Column != 32 || region.Spans[6].Style.Foreground != "accent" {
		t.Fatalf("rest/after offsets lost: %+v", region.Spans)
	}
	screen := terminal.NewScreen(a.width, 1, 0)
	screen.Feed([]byte(strings.Split(a.View(), "\n")[0]))
	cell := screen.Cells[0][24]
	if !found || cell.Text != "界" || !cell.Style.Bold || cell.Style.FG != color(a.Config.Palette().Warn, false) {
		t.Fatalf("custom style/offset lost: %+v", region.Spans)
	}

	b := statuslineApp(t, `{ logos = "glyph" }`)
	for _, name := range []string{strings.Repeat("界", 60), strings.Repeat("\u202e\u2066", 30)} {
		b.Config.Providers[name] = b.Config.Providers[b.Config.Provider]
		b.width, b.Session.Title, b.Config.Provider, b.connected = 50, "visible title", name, true
		for _, agent := range []bool{false, true} {
			if agent {
				b.home = &conversation{}
				b.shown.label = name
			}
			told(t, b)
			rows := strings.Split(ansi.Strip(b.View()), "\n")
			if !strings.Contains(rows[0], "visible title") || len(rows) != b.height {
				t.Fatalf("identity swallowed title: %q", rows[0])
			}
			for _, row := range rows {
				if ansi.StringWidth(row) != 50 || !utf8.ValidString(row) {
					t.Fatalf("header escaped the terminal: %q", row)
				}
			}
		}
		b.home = nil
	}
}

func TestStatuslineLegacyCornerKeepsTwoRows(t *testing.T) {
	a := statuslineApp(t, `{ logos = false, corner = { "title", "id" } }`, `wraith.capabilities.compact_header = false
wraith.ui.decode = nil`)
	a.Session.Title = "legacy title"
	told(t, a)
	region, ok := a.surfaceRegion("status")
	if _, header := a.surfaceRegion("header"); header || !ok || len(region.Lines) != 2 || region.Lines[0] != "legacy title" || region.Lines[1] != a.Session.ID[:8] {
		t.Fatalf("legacy corner changed: %+v", region)
	}
}

func TestStatuslineReconfigurationReplacesRegionsWithoutStatusChange(t *testing.T) {
	a := statuslineFixture(t, `local setup = require("wraith.statusline").setup
setup({ logos = false })
wraith.commands.create("corner-off", function()
	setup({ corner = false, logos = false })
end)
wraith.commands.create("header-bar", function()
	setup({ position = "header", logos = false })
end)
wraith.commands.create("bad-line", function()
	assert(not pcall(setup, { position = "unknown" }))
end)`)
	a.Session.Title = "kept title"
	told(t, a)
	listeners := len(a.plugins.Manifest().Listeners["status_changed"])
	original, _ := a.surfaceRegion("header")
	applyPluginEvents(t, a, a.runCommand("bad-line"))
	if current, _ := a.surfaceRegion("header"); current.ID != original.ID {
		t.Fatal("invalid setup replaced the valid header")
	}
	applyPluginEvents(t, a, a.runCommand("corner-off"))
	if _, ok := a.surfaceRegion("header"); ok {
		t.Fatalf("corner=false retained its header: %s", a.notice)
	}
	if _, ok := a.surfaceRegion("footer"); !ok || !strings.Contains(strings.Split(ansi.Strip(a.View()), "\n")[0], a.Session.Model) {
		t.Fatal("reconfiguration did not redraw footer/native header immediately")
	}
	a.Config.Appearance.HeaderModel = "hide"
	if strings.Contains(strings.Split(ansi.Strip(a.View()), "\n")[0], a.Session.Model) {
		t.Fatal("native header model setting stopped working")
	}
	applyPluginEvents(t, a, a.runCommand("header-bar"))
	if _, ok := a.surfaceRegion("footer"); ok {
		t.Fatal("position=header retained a footer")
	}
	if header, ok := a.surfaceRegion("header"); !ok || len(header.Lines) != 1 || !strings.Contains(header.Lines[0], "INSERT") || len(a.plugins.Manifest().Listeners["status_changed"]) != listeners {
		t.Fatal("header bar missing or setup accumulated listeners")
	}
}
