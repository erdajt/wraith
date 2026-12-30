package ui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/plugin"
)

// regionFixture publishes a typed frame through the host's checked surface boundary.
func regionFixture(t *testing.T, a *App, owner string, region plugin.SurfaceRegion) plugin.SurfaceRegion {
	t.Helper()
	store := a.plugins.Surfaces()
	id, err := store.Reserve(owner, "region")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.applySurfaceMutation(a.plugins, plugin.SurfaceMutation{Operation: "region.create", ID: id, Owner: owner, Lease: store.OwnerLease(owner), Region: &region}); err != nil {
		t.Fatal(err)
	}
	return a.surfaceRegions[id]
}

func TestSurfaceRegionsReplaceRestoreAndReserveLayout(t *testing.T) {
	a := pluginFixture(t, "")
	a.width, a.height = 90, 28
	regionFixture(t, a, "core", plugin.SurfaceRegion{Slot: "header", Lines: []string{"base header"}})
	regionFixture(t, a, "config", plugin.SurfaceRegion{Slot: "header", Lines: []string{"owned header"}})
	regionFixture(t, a, "config", plugin.SurfaceRegion{Slot: "sidebar", Width: 24, Lines: []string{"scope", "local only"}})
	regionFixture(t, a, "config", plugin.SurfaceRegion{Slot: "footer", Lines: []string{"owned footer"}})
	regionFixture(t, a, "config", plugin.SurfaceRegion{Slot: "welcome", Width: 16, Lines: []string{"custom workspace"}})
	regionFixture(t, a, "config", plugin.SurfaceRegion{Slot: "prompt", Lines: []string{"custom prompt"}})
	rows := strings.Split(ansi.Strip(a.View()), "\n")
	if !strings.HasPrefix(rows[0], "owned header") || !strings.Contains(rows[a.geometry().footerRow], "owned footer") || strings.Contains(strings.Join(rows, "\n"), a.Session.ID[:8]) || !strings.Contains(strings.Join(rows, "\n"), "custom workspace") || !strings.Contains(rows[a.geometry().promptText.y], "custom prompt") {
		t.Fatal("replacement regions were not visible in their slots")
	}
	if a.mainWidth() != 90 || a.conversationWidth() != 65 || a.windowPlaces()[0].width != 65 || !strings.Contains(rows[1][65:], "scope") {
		t.Fatal("sidebar did not reserve only the conversation body")
	}
	a.commandMode, a.command = true, "settings"
	if rows = strings.Split(ansi.Strip(a.View()), "\n"); !strings.Contains(rows[a.geometry().commandRow], ":settings") || !strings.Contains(rows[a.geometry().footerRow], "owned footer") {
		t.Fatal("footer replacement hid active command entry")
	}
	a.plugins.Surfaces().RevokeOwner("config")
	a.reconcileSurfaces()
	if a.conversationWidth() != a.mainWidth() || !strings.HasPrefix(ansi.Strip(a.View()), "base header") {
		t.Fatal("unload did not restore previous header and layout width")
	}
}

// TestAStatusRegionUsesOnlyTheCompactCorner retains legacy publication without another header row.
func TestAStatusRegionUsesOnlyTheCompactCorner(t *testing.T) {
	a := pluginFixture(t, `wraith.commands.create("publish", function() wraith.status.set("mode", { text = "MANUAL", header = "second" }) end)`)
	applyPluginEvents(t, a, a.runCommand("publish"))
	a.width, a.height = 90, 28
	native := strings.Split(ansi.Strip(a.View()), "\n")[0]
	regionFixture(t, a, "core", plugin.SurfaceRegion{Slot: "status", Lines: []string{"first of two", "second legacy row"}})
	rows := strings.Split(ansi.Strip(a.View()), "\n")
	for _, text := range []string{"first of two", "W R A I T H", a.Session.Model, "MANUAL"} {
		if !strings.Contains(rows[0], text) {
			t.Fatalf("compact header lost %q: %q", text, rows[0])
		}
	}
	if strings.Contains(strings.Join(rows, "\n"), "second legacy row") || strings.Contains(rows[0], "INSERT") {
		t.Fatal("legacy corner kept a second row or native editing status")
	}
	store := a.plugins.Surfaces()
	id, err := store.Reserve("core", "region")
	if err != nil {
		t.Fatal(err)
	}
	three := plugin.SurfaceRegion{Slot: "status", Lines: []string{"one", "two", "three"}}
	if err := a.applySurfaceMutation(a.plugins, plugin.SurfaceMutation{Operation: "region.create", ID: id, Owner: "core", Lease: store.OwnerLease("core"), Region: &three}); err == nil {
		t.Fatal("a status region of three lines was taken")
	}
	a.plugins.Surfaces().RevokeOwner("core")
	a.reconcileSurfaces()
	if row := strings.Split(ansi.Strip(a.View()), "\n")[0]; row != native {
		t.Fatalf("native header did not return: %q", row)
	}
}

func TestSurfaceBodyFramesClipAndOrderBelowDialogs(t *testing.T) {
	a := pluginFixture(t, `wraith.commands.create("input",function()
 wraith.ui.input({title="modal title"}, function() end)
end)`)
	a.width, a.height = 50, 18
	regionFixture(t, a, "config", plugin.SurfaceRegion{Slot: "body", Width: 100, Height: 200, Column: 45, Row: 4, Lines: []string{"clipped body", "never below body"}})
	regionFixture(t, a, "config", plugin.SurfaceRegion{Slot: "body", Width: 40, Height: 3, Lines: []string{"first layer"}})
	regionFixture(t, a, "config", plugin.SurfaceRegion{Slot: "body", Width: 40, Height: 3, Lines: []string{"second layer"}})
	rows := strings.Split(ansi.Strip(a.View()), "\n")
	if !strings.HasPrefix(rows[1], "second layer") || strings.Contains(strings.Join(rows[1+a.bodyHeight():], "\n"), "never below body") {
		t.Fatal("body region order or clipping changed native prompt rows")
	}
	for _, row := range rows {
		if ansi.StringWidth(row) != a.width {
			t.Fatalf("frame escaped terminal width: %d", ansi.StringWidth(row))
		}
	}
	result := a.runCommand("input")().(pluginResultMsg)
	a.openPluginDialog(a.plugins, result.Result.Effects[0].Data.(plugin.Dialog))
	if !strings.Contains(ansi.Strip(a.View()), "modal title") {
		t.Fatal("passive body frame obscured an active dialog")
	}
}

func TestContextRegionOwnsOnlyItsPublishedRow(t *testing.T) {
	a := pluginFixture(t, `assert(wraith.capabilities.context_region)
local context = wraith.regions.create({ slot = "context", lines = {} })
wraith.commands.create("contextframe", function(ctx)
	local lines = {}
	if ctx.argument ~= "empty" then
		lines = { ctx.argument == "blank" and "" or ctx.argument }
	end
	wraith.regions.set(context, { lines = lines })
end)`)
	deltas, err := preparePluginSurfaces(a.plugins, len(a.windows))
	if err != nil {
		t.Fatal(err)
	}
	a.installPluginSurfaces(deltas)
	a.width, a.height = 90, 28
	told(t, a)
	regionFixture(t, a, "core", plugin.SurfaceRegion{Slot: "footer", Lines: []string{"footer"}})
	regionFixture(t, a, "core", plugin.SurfaceRegion{Slot: "sidebar", Width: 24, Lines: []string{"sidebar"}})
	original := a.geometry()
	if original.contextRow != -1 || original.body.y != 1 {
		t.Fatal("empty context reserved a row")
	}

	for _, text := range []string{"latest prompt", "blank", "empty"} {
		applyPluginEvents(t, a, a.runCommand("contextframe "+text))
		g := a.geometry()
		rows := strings.Split(ansi.Strip(a.View()), "\n")
		if g.footerRow != 27 || g.prompt != original.prompt || g.promptText != original.promptText {
			t.Fatal("context moved the prompt or footer")
		}
		if text == "empty" {
			if g.contextRow != -1 || g.body.y != 1 || !strings.Contains(rows[1], "sidebar") {
				t.Fatal("empty publication did not return its row")
			}
		} else if g.contextRow != 1 || g.body.y != 2 || a.windowPlaces()[0].y != 2 || !strings.Contains(rows[2], "sidebar") {
			t.Fatalf("context %q did not shift conversation and sidebar together: geometry=%+v places=%+v row=%q notice=%q", text, g, a.windowPlaces(), rows[2], a.notice)
		} else if text == "blank" && strings.TrimSpace(rows[1]) != "" || text == "latest prompt" && !strings.HasPrefix(rows[1], text) {
			t.Fatalf("wrong context row: %q", rows[1])
		}
	}

	regionFixture(t, a, "core", plugin.SurfaceRegion{Slot: "context", Lines: []string{"older context"}})
	regionFixture(t, a, "config", plugin.SurfaceRegion{Slot: "context"})
	if g := a.geometry(); g.contextRow != -1 || strings.Contains(ansi.Strip(a.View()), "older context") {
		t.Fatal("new empty owner did not suppress older context")
	}
	a.plugins.Surfaces().RevokeOwner("config")
	a.reconcileSurfaces()
	if rows := strings.Split(ansi.Strip(a.View()), "\n"); a.geometry().body.y != 2 || !strings.HasPrefix(rows[1], "older context") {
		t.Fatal("unload did not restore older context")
	}

	a.width, a.height, a.Config.Tips = 50, 18, true
	a.Config.Appearance.PromptMaxLines = 100
	a.notice = "notice"
	a.Prompt.Set(strings.Repeat("draft\n", 20))
	regionFixture(t, a, "core", plugin.SurfaceRegion{Slot: "activity", Lines: []string{"one", "two", "three", "four", "five", "six"}})
	g := a.geometry()
	if g.body.y != 2 || g.body.height != 5 || g.promptText.height != 6 || g.footerRow != 17 || g.activityRows != 0 {
		t.Fatalf("minimum terminal lost body or input space: %+v", g)
	}
	if rows := strings.Split(ansi.Strip(a.View()), "\n"); len(rows) != 18 || !strings.HasPrefix(rows[1], "older context") || !strings.HasPrefix(rows[17], "footer") {
		t.Fatal("minimum terminal misplaced context or footer")
	}
}
