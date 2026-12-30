package ui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/session"
	"github.com/erdajt/wraith/internal/terminal"
)

func TestCompactHeaderKeepsExecutionAndFitsNativeModelPolicy(t *testing.T) {
	a := pluginFixture(t, `
wraith.commands.create("calm", function() wraith.status.set("mode", { text = "MANUAL", header = "second" }) end)
wraith.commands.create("alarm", function() wraith.status.set("mode", { text = "DANGEROUS", header = "warn" }) end)`)
	a.height = 18
	applyPluginEvents(t, a, a.runCommand("calm"))
	a.Session.Messages = []session.Message{{Role: "user", Content: "body starts here"}}
	for _, tt := range []struct {
		width int
		mode  string
		model bool
	}{{50, "auto", false}, {90, "auto", true}, {50, "show", true}, {90, "hide", false}} {
		a.width, a.Config.Appearance.HeaderModel = tt.width, tt.mode
		rows := strings.Split(ansi.Strip(a.View()), "\n")
		if strings.Contains(rows[0], "test-model") != tt.model || !strings.Contains(rows[0], "MANUAL") || !strings.Contains(rows[1], "YOU") || a.geometry().body.y != 1 {
			t.Fatalf("%+v: %q / %q", tt, rows[0], rows[1])
		}
		if strings.Contains(strings.Join(rows, "\n"), a.Session.ID[:8]) {
			t.Fatal("native frame retained the conversation id")
		}
		for _, row := range rows {
			if ansi.StringWidth(row) != tt.width {
				t.Fatalf("frame width: %q", row)
			}
		}
	}
	a.Session.Model, a.Config.Appearance.HeaderModel = "M123456", "auto"
	for _, tt := range []struct {
		width   int
		visible bool
	}{{51, false}, {52, true}} {
		a.width = tt.width
		if row := ansi.Strip(a.headerLine(a.Config.Palette(), a.width)); strings.Contains(row, "M123456") != tt.visible {
			t.Fatalf("auto model boundary at width %d: %q", tt.width, row)
		}
	}
	applyPluginEvents(t, a, a.runCommand("alarm"))
	a.width, a.connected = 50, true
	a.Config.Provider = "界\n\x1b[31m" + strings.Repeat("provider", 20)
	a.Session.Model = "界é\n\x1b[31mmodel"
	a.Config.Appearance.HeaderModel = "show"
	a.Prompt.Count = strings.Repeat("9", 100)
	a.Prompt.Mode = "normal"
	row := a.headerLine(a.Config.Palette(), a.width)
	if plain := ansi.Strip(row); strings.Contains(plain, "\n") || !strings.Contains(plain, "DANGEROUS") || !strings.Contains(plain, "界é model") || ansi.StringWidth(plain) != 50 {
		t.Fatalf("bounded header lost model or dangerous mode: %q", row)
	}
	screen := terminal.NewScreen(50, 1, 0)
	screen.Feed([]byte(row))
	if cell := screen.Cells[0][40]; cell.Text != "D" || cell.Style.FG != color(a.Config.Palette().Warn, false) || !cell.Style.Bold {
		t.Fatalf("dangerous mode lost its warning style: %+v", cell)
	}
}

func TestCompactHeaderOwnershipDoesNotInferFooterContents(t *testing.T) {
	a := pluginFixture(t, `assert(wraith.capabilities.compact_header)
package.preload.mode = function() return { setup = function()
 wraith.commands.create("alarm", function() wraith.status.set("mode", { text = "DANGEROUS", header = "warn" }) end)
end } end
wraith.plugins.load("mode")`)
	applyPluginEvents(t, a, a.runCommand("alarm"))
	a.width, a.height = 90, 28
	regionFixture(t, a, "core", plugin.SurfaceRegion{Slot: "footer", Lines: []string{"unrelated footer"}})
	if row := strings.Split(ansi.Strip(a.View()), "\n")[0]; !strings.Contains(row, "test-model") {
		t.Fatal("footer ownership hid the native model")
	}
	regionFixture(t, a, "config", plugin.SurfaceRegion{Slot: "header", Lines: []string{"complete header"}})
	a.Config.Appearance.HeaderModel = "show"
	if row := strings.Split(ansi.Strip(a.View()), "\n")[0]; strings.TrimSpace(row) != "complete header" {
		t.Fatal("native header escaped full region ownership")
	}
	a.plugins.Surfaces().RevokeOwner("config")
	a.reconcileSurfaces()
	if row := strings.Split(ansi.Strip(a.View()), "\n")[0]; !strings.Contains(row, "test-model") {
		t.Fatal("header unload did not restore native model beside unrelated footer")
	}
	a.width = 50
	for _, corner := range []string{strings.Repeat("界", 30), ""} {
		regionFixture(t, a, "core", plugin.SurfaceRegion{Slot: "status", Lines: []string{corner}})
		if row := strings.Split(ansi.Strip(a.View()), "\n")[0]; !strings.Contains(row, "DANGEROUS") || strings.Contains(row, "INSERT") || ansi.StringWidth(row) != 50 {
			t.Fatalf("legacy corner displaced native execution mode: %q", row)
		}
	}
}
