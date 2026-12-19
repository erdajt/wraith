package ui

import (
	"reflect"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/session"
)

func regionLinkFixture(t *testing.T) *App {
	t.Helper()
	a := pluginFixture(t, `assert(wraith.capabilities.region_links)
local calls = 0
wraith.commands.create("linkhit", function()
	calls = calls + 1
	wraith.notify("old " .. calls)
end)
local id = wraith.regions.create({
	slot = "context",
	lines = { "go" },
	links = {
		{ start = 0, ["end"] = 2, action = "command.linkhit" },
	},
})
wraith.commands.create("redrawlink", function()
	wraith.regions.set(id, { lines = { "go!" } })
	wraith.regions.set(id, { lines = { "go" } })
end)
wraith.commands.create("rebindlink", function()
	wraith.commands.create("linkhit", function()
		calls = calls + 1
		wraith.notify("new " .. calls)
	end, "", { replace = true })
end)`)
	deltas, err := preparePluginSurfaces(a.plugins, len(a.windows))
	if err != nil {
		t.Fatal(err)
	}
	a.installPluginSurfaces(deltas)
	a.width, a.height = 100, 30
	a.Session.Messages = []session.Message{{Role: "assistant", Content: strings.Repeat("body\n", 50)}}
	a.Prompt.Set("unsent draft")
	a.View()
	return a
}

func regionPointer(t *testing.T, a *App, action tea.MouseAction, button tea.MouseButton, x, y int) {
	t.Helper()
	_, cmd := a.Update(tea.MouseMsg{Action: action, Button: button, X: x, Y: y})
	applyPluginEvents(t, a, cmd)
}

func TestRegionLinkGesturesRetainTheirPaintedOwner(t *testing.T) {
	for _, change := range []string{"tick", "legacy release", "right release", "motion", "revision", "popup", "resize", "empty owner", "unload", "reload", "agent", "completion", "mouse disabled", "float", "rebind"} {
		t.Run(change, func(t *testing.T) {
			a := regionLinkFixture(t)
			regionPointer(t, a, tea.MouseActionPress, tea.MouseButtonLeft, 0, 1)
			if a.regionPress == nil || strings.HasPrefix(a.notice, "old ") {
				t.Fatal("press did not retain its receipt or invoked an action")
			}

			switch change {
			case "tick":
				a.Update(tick(time.Now()))
			case "motion":
				regionPointer(t, a, tea.MouseActionMotion, tea.MouseButtonLeft, 1, 1)
				regionPointer(t, a, tea.MouseActionMotion, tea.MouseButtonLeft, 0, 1)
			case "revision":
				applyPluginEvents(t, a, a.runCommand("redrawlink"))
			case "popup":
				a.popup = &menu{Kind: "settings"}
				a.Update(nil)
				a.popup = nil
			case "resize":
				a.Update(tea.WindowSizeMsg{Width: 99, Height: 30})
				a.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
			case "empty owner":
				regionFixture(t, a, "core", plugin.SurfaceRegion{Slot: "context"})
			case "unload":
				a.plugins.Surfaces().RevokeOwner("config")
			case "reload":
				reload(t, a)
			case "agent":
				replies(a, func(string) string { return "finished" })
				root := a.shown
				child := begin(t, a, conversationSpec{Prompt: "task", Label: "scout"})
				a.watch(child.Session.ID)
				a.Update(nil)
				a.watch(root.Session.ID)
			case "completion":
				a.Prompt.Set("/he")
				a.Update(nil)
				a.Prompt.Set("")
			case "mouse disabled":
				a.Config.Appearance.Mouse = false
				a.Update(nil)
				a.Config.Appearance.Mouse = true
			case "float":
				buffer := surfaceFixture(t, a, false)
				handle := surfaceWindowFixture(t, a, buffer.ID, false)
				window := a.windows[handle].surface.window
				window.Kind, window.Area, window.Width, window.Height = "float", "screen", 20, 5
				if err := a.applySurfaceMutation(a.plugins, plugin.SurfaceMutation{Operation: "window.configure", ID: window.ID, Owner: window.Owner, Lease: a.plugins.Surfaces().OwnerLease(window.Owner), Expected: window.Revision, Window: &window}); err != nil {
					t.Fatal(err)
				}
				a.Update(nil)
				if err := a.closeSurfaceWindow(window.ID); err != nil {
					t.Fatal(err)
				}
			case "rebind":
				applyPluginEvents(t, a, a.runCommand("rebindlink"))
			}

			button := tea.MouseButtonLeft
			if change == "legacy release" {
				button = tea.MouseButtonNone
			} else if change == "right release" {
				button = tea.MouseButtonRight
			}
			before, window, focus, draft := *a.conversationView, a.windowID, a.focus, a.Prompt.String()
			regionPointer(t, a, tea.MouseActionRelease, button, 0, 1)
			want := change == "tick" || change == "legacy release"
			if (a.notice == "old 1") != want || strings.HasPrefix(a.notice, "new ") || a.regionPress != nil {
				t.Fatalf("gesture %s dispatched incorrectly: %q", change, a.notice)
			}
			if !want && (!reflect.DeepEqual(before, *a.conversationView) || window != a.windowID || focus != a.focus || draft != a.Prompt.String()) {
				t.Fatal("canceled release changed navigation or draft")
			}
			if change == "rebind" {
				a.View()
				regionPointer(t, a, tea.MouseActionPress, tea.MouseButtonLeft, 0, 1)
				regionPointer(t, a, tea.MouseActionRelease, tea.MouseButtonNone, 0, 1)
				if a.notice != "new 1" {
					t.Fatalf("fresh click did not use the new binding exactly once: %q", a.notice)
				}
			}
		})
	}
}

func TestLatestUserRegionJumpsOnlyOnRelease(t *testing.T) {
	a := pluginFixture(t, `local id
wraith.events.on("status_changed", function(ctx)
	local latest = ctx.status.latest_user
	if latest and ctx.status.working then
		local frame = {
			lines = { "jump" },
			links = { { start = 0, ["end"] = 4, action = "message.jump", argument = latest.id } },
		}
		if id then
			wraith.regions.set(id, frame)
		else
			frame.slot = "context"
			id = wraith.regions.create(frame)
		end
	end
end)`)
	a.width, a.height, a.busy, a.agentStopped = 100, 30, true, false
	a.Session.Messages = []session.Message{{Role: "user", Content: "target"}, {Role: "assistant", Content: strings.Repeat("answer\n", 50)}}
	a.Prompt.Set("keep draft")
	told(t, a)
	a.View()
	before, focus := *a.conversationView, a.focus
	regionPointer(t, a, tea.MouseActionPress, tea.MouseButtonLeft, 1, 1)
	if !reflect.DeepEqual(before, *a.conversationView) || a.focus != focus {
		t.Fatal("press moved conversation")
	}
	regionPointer(t, a, tea.MouseActionRelease, tea.MouseButtonNone, 1, 1)
	a.View()
	if a.follow || a.selected != 0 || !a.jumpHold || a.focus != "chat" || a.chatCursor != 0 || a.offset != 0 || a.rows[0].Section != "header" || a.rows[0].Message != 0 || a.Prompt.String() != "keep draft" {
		t.Fatal("release did not jump to the exact shown user message")
	}
}

func TestRegionLinksUseOnlyVisibleSourceCells(t *testing.T) {
	a := pluginFixture(t, "")
	a.width, a.height = 50, 18
	line := "a\t界é\u202e" + strings.Repeat("x", 36) + "界"
	regionFixture(t, a, "config", plugin.SurfaceRegion{Slot: "context", Lines: []string{line}, Links: []plugin.SurfaceLink{
		{Start: 1, End: 2, Action: "noop"}, {Start: 2, End: 3, Action: "noop"},
		{Start: 3, End: 5, Action: "noop"}, {Start: 5, End: 6, Action: "noop"}, {Start: 6, End: 43, Action: "noop"},
	}})
	rows := strings.Split(ansi.Strip(a.View()), "\n")
	if rows[1] != "a   界é<202e>"+strings.Repeat("x", 36)+" " {
		t.Fatalf("unexpected displayed source: %q", rows[1])
	}
	want := []windowRect{{1, 1, 3, 1}, {4, 1, 2, 1}, {6, 1, 1, 1}, {7, 1, 6, 1}, {13, 1, 36, 1}}
	var got []windowRect
	for _, hit := range a.regionFrame {
		got = append(got, hit.rect)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("visible ranges: got %+v, want %+v", got, want)
	}
	regionPointer(t, a, tea.MouseActionPress, tea.MouseButtonLeft, 49, 1)
	if a.regionPress != nil {
		t.Fatal("padding after clipped wide glyph was clickable")
	}

	regionFixture(t, a, "core", plugin.SurfaceRegion{Slot: "context", Lines: []string{"\u0301a👩‍💻z"}, Links: []plugin.SurfaceLink{
		{Start: 0, End: 1, Action: "noop"}, {Start: 2, End: 5, Action: "noop"},
	}})
	rows = strings.Split(ansi.Strip(a.View()), "\n")
	if rows[1] != "\u0301a👩‍💻z"+strings.Repeat(" ", 46) || len(a.regionFrame) != 1 || a.regionFrame[0].rect != (windowRect{1, 1, 2, 1}) {
		t.Fatalf("emoji or invisible combining range differed from painted cells: %q, %+v", rows[1], a.regionFrame)
	}
}

func TestCoveredRegionRequiresANewVisibleFrame(t *testing.T) {
	a := regionLinkFixture(t)
	buffer := surfaceFixture(t, a, false)
	handle := surfaceWindowFixture(t, a, buffer.ID, false)
	window := a.windows[handle].surface.window
	window.Kind, window.Area, window.Width, window.Height = "float", "screen", 20, 5
	if err := a.applySurfaceMutation(a.plugins, plugin.SurfaceMutation{Operation: "window.configure", ID: window.ID, Owner: window.Owner, Lease: a.plugins.Surfaces().OwnerLease(window.Owner), Expected: window.Revision, Window: &window}); err != nil {
		t.Fatal(err)
	}
	a.View()
	regionPointer(t, a, tea.MouseActionPress, tea.MouseButtonLeft, 0, 1)
	if a.windowID != handle || a.regionPress != nil {
		t.Fatal("new click did not reach the screen float above the body")
	}
	if err := a.closeSurfaceWindow(window.ID); err != nil {
		t.Fatal(err)
	}
	regionPointer(t, a, tea.MouseActionPress, tea.MouseButtonLeft, 0, 1)
	regionPointer(t, a, tea.MouseActionRelease, tea.MouseButtonNone, 0, 1)
	if strings.HasPrefix(a.notice, "old ") || a.regionPress != nil {
		t.Fatal("a link hidden in the painted frame became clickable before redraw")
	}

	a.View()
	regionPointer(t, a, tea.MouseActionPress, tea.MouseButtonLeft, 0, 1)
	regionPointer(t, a, tea.MouseActionRelease, tea.MouseButtonNone, 0, 1)
	if a.notice != "old 1" {
		t.Fatalf("newly visible link did not dispatch: %q", a.notice)
	}
}

func TestNewPreviewPressWinsOverOldFooterLink(t *testing.T) {
	a := regionLinkFixture(t)
	regionFixture(t, a, "core", plugin.SurfaceRegion{Slot: "footer", Lines: []string{"old footer link"}, Links: []plugin.SurfaceLink{{Start: 0, End: 15, Action: "command.linkhit"}}})
	a.View()
	m := inspectRequest(t, a)
	a.previewFrame(m)
	regionPointer(t, a, tea.MouseActionPress, tea.MouseButtonLeft, 2, 29)
	if a.decision == nil || a.decision.reason != "reject" || a.regionPress != nil {
		t.Fatal("stale footer link intercepted current preview rejection")
	}
}
