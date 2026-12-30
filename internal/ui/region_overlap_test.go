package ui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/erdajt/wraith/internal/plugin"
)

// TestRegionRemovedWhileAnEarlierFrameIsOnItsWayIsGone draws a frame and removes the region before the workspace
// has taken the frame in, the way a clock that ticks beside an event does. the region goes, whichever of the two
// the workspace takes in first: one left behind stays on screen with nobody to redraw or remove it.
func TestRegionRemovedWhileAnEarlierFrameIsOnItsWayIsGone(t *testing.T) {
	for _, order := range []string{"frame first", "removal first"} {
		t.Run(order, func(t *testing.T) {
			a := pluginFixture(t, `
local region
wraith.commands.create("make", function() region = wraith.regions.create({ slot = "activity", lines = { "agent · 16s" } }) end)
wraith.commands.create("tick", function() wraith.regions.set(region, { lines = { "agent · 17s" } }) end)
wraith.commands.create("done", function() wraith.regions.delete(region) end)
`)
			run := func(name string) any {
				for _, command := range a.pluginManifest.Commands {
					if command.Name == name {
						return a.callPlugin(command.Callback, "", "")()
					}
				}
				t.Fatalf("no command %s", name)
				return nil
			}
			a.Update(run("make"))
			if region, ok := a.surfaceRegion("activity"); !ok || region.Lines[0] != "agent · 16s" {
				t.Fatalf("the region was not drawn: %q", a.notice)
			}
			frame, removal := run("tick"), run("done")
			if order == "frame first" {
				a.Update(frame)
				a.Update(removal)
			} else {
				a.Update(removal)
				a.Update(frame)
			}
			if region, ok := a.surfaceRegion("activity"); ok || strings.Contains(a.notice, "lua") {
				t.Fatalf("a removed region is still on screen, or its late frame is reported as a fault: %q · %q", region.Lines, a.notice)
			}
		})
	}
}

// TestRegionRemovedBeforeItWasEverDrawnIsGone creates a region and removes it before the workspace has taken the
// creation in, the way a command that ends at once does to the strip that announces it. nothing of it is drawn,
// whichever of the two the workspace takes in first.
func TestRegionRemovedBeforeItWasEverDrawnIsGone(t *testing.T) {
	for _, order := range []string{"creation first", "removal first"} {
		t.Run(order, func(t *testing.T) {
			a := pluginFixture(t, `
local region
wraith.commands.create("make", function() region = wraith.regions.create({ slot = "activity", lines = { "rm · 0s" } }) end)
wraith.commands.create("done", function()
  local removed, reason = pcall(wraith.regions.delete, region)
  if not removed then wraith.notify("refused: " .. tostring(reason)) end
end)
`)
			run := func(name string) any {
				for _, command := range a.pluginManifest.Commands {
					if command.Name == name {
						return a.callPlugin(command.Callback, "", "")()
					}
				}
				t.Fatalf("no command %s", name)
				return nil
			}
			creation, removal := run("make"), run("done")
			if order == "creation first" {
				a.Update(creation)
				a.Update(removal)
			} else {
				a.Update(removal)
				a.Update(creation)
			}
			if region, ok := a.surfaceRegion("activity"); ok || strings.Contains(a.notice, "lua") || strings.Contains(a.notice, "refused") {
				t.Fatalf("a region removed before it was drawn is on screen, or its removal is a fault: %q · %q", region.Lines, a.notice)
			}
		})
	}
}

// TestAWindowIsClosedAsItIs when it was changed by a callback the host had not taken in yet, and only once.
func TestAWindowIsClosedAsItIs(t *testing.T) {
	a := pluginFixture(t, `
local window
wraith.commands.create("page", function()
	window = wraith.windows.open(wraith.buffers.create({ lines = { "page" } }), { kind = "float", width = 20, height = 5 })
end)
wraith.commands.create("turn", function() wraith.windows.configure(window, { title = "turned" }) end)
wraith.commands.create("close", function()
	if pcall(wraith.windows.get, window) then wraith.windows.close(window) else wraith.notify("closed already") end
end)`)
	run := func(name string) any { return a.callPlugin(created(t, a, name), "", "")() }
	a.Update(run("page"))
	turned, closed, again := run("turn"), run("close"), run("close")
	for _, result := range []any{turned, closed, again} {
		a.Update(result)
	}
	if len(a.surfaceWindows) != 0 || a.notice != "closed already" {
		t.Fatalf("%d windows are open: %q", len(a.surfaceWindows), a.notice)
	}
}

// ownBuffers counts the buffers packages made.
func ownBuffers(a *App) (count int) {
	for _, buffer := range a.plugins.Surfaces().Index().Buffers {
		if buffer.Projection == "" {
			count++
		}
	}
	return count
}

// TestAPageWithKeysIsWholeForTheNextCallback although the workspace takes in the one that made it change by change, and
// other callbacks run as soon as its keys are accepted.
func TestAPageWithKeysIsWholeForTheNextCallback(t *testing.T) {
	a := pluginFixture(t, `
local buffer, window
wraith.commands.create("page", function()
	buffer = wraith.buffers.create({ lines = { "one" } })
	window = wraith.windows.open(buffer, { kind = "float", width = 20, height = 5 })
	for _, key in ipairs({ "a", "b", "c", "d", "e", "f" }) do
		wraith.buffers.set_keymap(buffer, "buffer.normal", key, function() end)
	end
end)
wraith.commands.create("gone", function()
	assert(#wraith.buffers.get(buffer).keymaps == 6)
	wraith.windows.close(window)
	wraith.buffers.delete(buffer)
end)`)
	page, gone := created(t, a, "page"), created(t, a, "gone")
	for range 30 {
		opened := a.callPlugin(page, "", "")
		closed := a.callPlugin(gone, "", "")
		a.Update(opened())
		a.Update(closed())
		if ownBuffers(a) != 0 || len(a.surfaceWindows) != 0 || strings.Contains(a.notice, "lua") {
			t.Fatalf("%d buffers and %d windows are left: %q", ownBuffers(a), len(a.surfaceWindows), a.notice)
		}
	}
}

// TestAPageIsFoundBeforeItIsOnScreen by a callback that runs between the one that opened it and the workspace, the way
// an event does that comes as a page opens. it is drawn again, or closed, and its package never takes it for gone.
func TestAPageIsFoundBeforeItIsOnScreen(t *testing.T) {
	page := `
local buffer, window
wraith.commands.create("page", function()
	buffer = wraith.buffers.create({ lines = { "first" } })
	window = wraith.windows.open(buffer, { kind = "float", width = 20, height = 5, focus = true })
end)
wraith.commands.create("draw", function()
	assert(wraith.windows.get(window).buffer_id == buffer)
	wraith.buffers.set_lines(buffer, 0, -1, { "again" })
	wraith.buffers.set_spans(buffer, {})
end)
wraith.commands.create("style", function()
	wraith.buffers.set_spans(buffer, { { start = { line = 0, column = 0 }, ["end"] = { line = 0, column = 1 }, style = { bold = true } } })
end)
wraith.commands.create("turn", function()
	wraith.windows.configure(window, { title = "turned" })
	wraith.windows.focus(window)
end)
wraith.commands.create("close", function() wraith.windows.close(window) end)
wraith.commands.create("drop", function() wraith.buffers.delete(buffer) end)`
	for _, test := range []struct{ calls, want string }{
		{"page draw", "again"}, {"page draw draw", "again"}, {"page close", ""}, {"page drop", ""}, {"page draw drop", ""},
		{"page style", "first"}, {"page style draw style", "again"}, {"page turn style", "first"},
	} {
		for _, order := range []string{"in order", "the page last"} {
			t.Run(test.calls+" "+order, func(t *testing.T) {
				a := pluginFixture(t, page)
				a.width, a.height = 80, 24
				var results []any
				for _, name := range strings.Fields(test.calls) {
					results = append(results, a.callPlugin(created(t, a, name), "", "")())
				}
				if order == "the page last" {
					results = append(results[1:], results[0])
				}
				for _, result := range results {
					a.Update(result)
				}
				dropped := strings.Contains(test.calls, "drop")
				if got := readerText(a); got != test.want || strings.Contains(a.notice, "lua") || (len(a.surfaceWindows) == 0) != (test.want == "") || dropped != (ownBuffers(a) == 0) {
					t.Fatalf("the page shows %q, %q", got, a.notice)
				}
			})
		}
	}

	a := pluginFixture(t, page)
	opened, closed := a.callPlugin(created(t, a, "page"), "", "")(), a.callPlugin(created(t, a, "close"), "", "")()
	a.Update(closed)
	if a.Update(opened); len(a.surfaceWindows) != 0 || strings.Contains(a.notice, "lua") {
		t.Fatalf("a page closed before it came is open: %q", a.notice)
	}
}

// TestAKeyThatWasNotTakenInKeepsNothing when the host refused what came before it in the same callback.
func TestAKeyThatWasNotTakenInKeepsNothing(t *testing.T) {
	a := pluginFixture(t, `
wraith.commands.create("page", function()
	local buffer = wraith.buffers.create({ lines = { "page" } })
	wraith.windows.open(buffer, { kind = "float", width = 20, height = 5, focus = true })
	wraith.buffers.set_keymap(buffer, "buffer.normal", "x", function() end)
end)
wraith.commands.create("other", function() wraith.commands.create("late", function() end) end)`)
	before := len(a.pluginManifest.Callbacks)
	a.editing = true
	a.Update(a.callPlugin(created(t, a, "page"), "", "")())
	if !strings.Contains(a.notice, "surface focus is unavailable") {
		t.Fatalf("the page was opened over a dialog: %q", a.notice)
	}
	if a.Update(a.callPlugin(created(t, a, "other"), "", "")()); len(a.pluginManifest.Callbacks) != before+1 {
		t.Fatalf("%d callbacks are kept, %d before the page: %s", len(a.pluginManifest.Callbacks), before, a.notice)
	}
}

// TestARegionShowsTheFrameThatFollowedItsCreation when both were made before the workspace took either in, the way a
// status line draws once for the status and once more for the branch.
func TestARegionShowsTheFrameThatFollowedItsCreation(t *testing.T) {
	for _, order := range []string{"creation first", "frame first"} {
		t.Run(order, func(t *testing.T) {
			a := pluginFixture(t, `
local region
wraith.commands.create("make", function() region = wraith.regions.create({ slot = "footer", lines = { "no branch" } }) end)
wraith.commands.create("tick", function() wraith.regions.set(region, { lines = { "main" } }) end)
`)
			run := func(name string) any {
				for _, command := range a.pluginManifest.Commands {
					if command.Name == name {
						return a.callPlugin(command.Callback, "", "")()
					}
				}
				t.Fatalf("no command %s", name)
				return nil
			}
			creation, frame := run("make"), run("tick")
			if order == "creation first" {
				a.Update(creation)
				a.Update(frame)
			} else {
				a.Update(frame)
				a.Update(creation)
			}
			if region, ok := a.surfaceRegion("footer"); !ok || region.Lines[0] != "main" || strings.Contains(a.notice, "lua") {
				t.Fatalf("the later frame is not on screen: %q · %q", region.Lines, a.notice)
			}
		})
	}
}

// TestChangesOfAPageKeepTheirOrder when a later callback gets to the workspace while an earlier one still asks for
// something. what waited comes on screen also when the earlier change is refused, and the text of the user stays.
func TestChangesOfAPageKeepTheirOrder(t *testing.T) {
	a := pluginFixture(t, `
local page, window, region, notes
wraith.commands.create("open", function()
	page = wraith.buffers.create({ lines = { "first" } })
	notes = wraith.buffers.create({ lines = { "yours" }, editable = true })
	window = wraith.windows.open(page, { kind = "float", width = 20, height = 5 })
	region = wraith.regions.create({ slot = "footer", lines = { "first" } })
end)
wraith.commands.create("older", function()
	wraith.jobs.list({}, function() end)
	wraith.buffers.set_lines(page, 0, -1, { "older" })
	wraith.regions.set(region, { lines = { "older" } })
end)
wraith.commands.create("newer", function()
	wraith.buffers.set_lines(page, 0, -1, { "newer" })
	wraith.regions.set(region, { lines = { "newer" } })
end)
wraith.commands.create("front", function() wraith.windows.configure(window, { title = "front", focus = true }) end)
wraith.commands.create("last", function() wraith.buffers.set_lines(page, 0, -1, { "last" }) end)
wraith.commands.create("notes", function(ctx) wraith.buffers.set_lines(notes, 0, -1, { "a package" }) end)
wraith.commands.create("slow", function()
	wraith.jobs.list({}, function() end)
	wraith.windows.configure(second, { title = "late" })
	wraith.buffers.set_lines(page, 0, -1, { "late" })
end)
wraith.commands.create("shut", function() wraith.windows.close(second) end)
wraith.commands.create("other", function()
	second = wraith.windows.open(page, { kind = "float", width = 20, height = 5, focus = true })
end)`)
	run := func(name string) tea.Msg { return a.callPlugin(created(t, a, name), "", "")() }
	shows := func(want string) {
		t.Helper()
		var page string
		for _, buffer := range a.surfaceBuffers {
			if buffer.Projection == "" && !buffer.Editable {
				page = buffer.Lines[0]
			}
		}
		if region, _ := a.surfaceRegion("footer"); page != want || want != "last" && region.Lines[0] != want {
			t.Fatalf("the page shows %q and the region %q: %q", page, region.Lines, a.notice)
		}
	}
	a.Update(run("open"))

	older, newer := run("older"), run("newer")
	_, asks := a.update(older)
	a.Update(newer)
	if region, _ := a.surfaceRegion("footer"); region.Lines[0] != "newer" {
		t.Fatalf("a frame waits for one it draws over: %q", region.Lines)
	}
	a.Update(asks().(tea.BatchMsg)[1]())
	shows("newer")

	a.Update(run("other"))
	_, asks = a.update(run("slow"))
	a.Update(run("shut"))
	if len(a.surfaceWindows) != 1 {
		t.Fatalf("%d windows are open while a callback waits: %q", len(a.surfaceWindows), a.notice)
	}
	if a.Update(asks().(tea.BatchMsg)[1]()); strings.Contains(a.notice, "lua") {
		t.Fatal(a.notice)
	}

	front, last := run("front"), run("last")
	a.popup = &menu{}
	a.Update(last)
	a.Update(front)
	a.popup = nil
	shows("last")

	one, two := run("notes"), run("notes")
	for id, buffer := range a.surfaceBuffers {
		if buffer.Editable && buffer.Projection == "" {
			typed := plugin.SurfaceMutation{Operation: "buffer.set_lines", ID: id, Expected: buffer.Revision, End: 1, Lines: []string{"typed"}}
			if _, err := a.plugins.Surfaces().HostApply(typed); err != nil {
				t.Fatal(err)
			}
			a.Update(one)
			a.Update(two)
			if text := a.surfaceBuffers[id].Lines[0]; text != "typed" {
				t.Fatalf("the text of the user was written over: %q", text)
			}
		}
	}

	for range 70 {
		last, other := run("last"), run("other")
		a.popup = &menu{}
		a.Update(other)
		a.Update(last)
		a.popup = nil
	}
	if a.Update(run("other")); len(a.surfaceWindows) != 2 {
		t.Fatalf("windows that were refused count to the limit: %q", a.notice)
	}
}
