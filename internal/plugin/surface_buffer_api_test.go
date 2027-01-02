package plugin

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/erdajt/wraith/internal/config"
)

func TestLuaBufferAPIStagesTypedTextAndRejectsInvalidOptions(t *testing.T) {
	directory := t.TempDir()
	source := `
assert(#wraith.buffers.list() == 0 and #wraith.regions.list() == 0)
local b = wraith.buffers.create({name="notes", editable=true, lines={"écho", "two"}})
assert(wraith.buffers.get(b).text_revision == 1)
assert(#wraith.buffers.get(b).keymaps == 0 and #wraith.buffers.get(b).spans == 0)
assert(#wraith.buffers.get_lines(b,0,0).lines == 0)
assert(wraith.buffers.set_lines(b, 1, -1, {"next"}) == 2)
local page = wraith.buffers.get_lines(b, 0, -1)
assert(page.lines[1] == "écho" and page.lines[2] == "next" and page.next == 2)
assert(not pcall(wraith.buffers.set_lines, b, 0, 1, {"stale"}, 1))
assert(not pcall(wraith.buffers.get_lines, b, 0.5, 1))
assert(not pcall(wraith.buffers.set_lines, b, 0, "1", {"wrong"}))
assert(not pcall(wraith.buffers.create, {lines={"text"}, mystery=true}))
assert(not pcall(wraith.buffers.create, {lines={string.char(255)}}))
assert(not pcall(wraith.buffers.set_lines, b, 0, 1, {string.char(255)}))
assert(wraith.ui.decode(string.char(255)) == "�")
local ok,err = pcall(wraith.buffers.create,{[string.rep("x",1024*1024+1)]=true})
assert(not ok and tostring(err):find("1 mib",1,true))
assert(wraith.buffers.set_spans(b, {{start={line=0,column=0}, ["end"]={line=0,column=1}, style={foreground="accent"}}}) == 3)
assert(wraith.buffers.set_spans(b, {}) == 4)
assert(wraith.buffers.native("prompt") == nil)
assert(#wraith.buffers.list() == 1)
`
	if err := os.WriteFile(filepath.Join(directory, "init.lua"), []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	runtime, err := openAt(t.Context(), directory, config.Default(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	manifest := runtime.Manifest()
	if len(manifest.Surface) != 4 || len(runtime.Surfaces().Index().Buffers) != 0 {
		t.Fatalf("startup mutations: %+v", manifest.Surface)
	}
	for _, mutation := range manifest.Surface {
		if _, err := runtime.Surfaces().Apply(mutation); err != nil {
			t.Fatal(err)
		}
	}
	buffer, _ := runtime.Surfaces().Buffer(manifest.Surface[0].ID)
	if buffer.Lines[1] != "next" || buffer.Revision != 4 || buffer.TextRevision != 2 {
		t.Fatalf("committed buffer: %+v", buffer)
	}
}

// TestTheLaterDrawingOfAPageStays although it was made before the workspace had taken in the earlier one, and so does a
// part of it or its styles. what the user wrote meanwhile is not written over.
func TestTheLaterDrawingOfAPageStays(t *testing.T) {
	r := openTestRuntime(t, `
local bold = { { start = { line = 0, column = 0 }, ["end"] = { line = 0, column = 1 }, style = { bold = true } } }
local page, notes
wraith.commands.create("open", function()
	page = wraith.buffers.create({ lines = { "reading" } })
	notes = wraith.buffers.create({ lines = { "yours" }, editable = true })
end)
wraith.commands.create("draw", function(ctx)
	wraith.buffers.set_lines(page, 0, -1, { ctx.argument, "end" })
	wraith.buffers.set_spans(page, bold)
end, "", { arguments = true })
wraith.commands.create("part", function() wraith.buffers.set_lines(page, 0, 1, { "part" }) end)
wraith.commands.create("styles", function() wraith.buffers.set_spans(page, bold) end)
wraith.commands.create("notes", function(ctx) wraith.buffers.set_lines(notes, 0, -1, { ctx.argument }) end, "", { arguments = true })`)
	run := func(name, argument string) []Effect {
		t.Helper()
		result := submitManagerCommand(t, r, name, argument)
		if result.Err != nil {
			t.Fatal(result.Err)
		}
		return result.Effects
	}
	apply := func(effects []Effect) (failed error) {
		for _, effect := range effects {
			if _, err := r.Surfaces().Apply(effect.Data.(SurfaceMutation)); err != nil {
				failed = err
			}
		}
		return failed
	}
	opened := run("open", "")
	if err := apply(opened); err != nil {
		t.Fatal(err)
	}

	drawn := append(run("draw", "first"), run("draw", "second")...)
	drawn = append(append(drawn, run("part", "")...), run("styles", "")...)
	if err := apply(drawn); err != nil {
		t.Fatal(err)
	}
	page, err := r.Surfaces().Buffer(opened[0].Argument)
	if err != nil || !slices.Equal(page.Lines, []string{"part", "end"}) || len(page.Spans) != 1 {
		t.Fatalf("the page shows %+v, %v", page, err)
	}

	mine := run("notes", "mine")
	typed := SurfaceMutation{Operation: "buffer.set_lines", ID: opened[1].Argument, Owner: "config", Expected: 1, End: 1, Lines: []string{"typed"}}
	if _, err := r.Surfaces().HostApply(typed); err != nil {
		t.Fatal(err)
	}
	if err := apply(mine); err == nil || !strings.Contains(err.Error(), "expected revision") {
		t.Fatalf("the text of the user was written over: %v", err)
	}
}

// TestAWindowIsConfiguredAsItIsByThen and keeps the cursor the user moved meanwhile, unless the page names one. a page
// that names the revision it saw is refused.
func TestAWindowIsConfiguredAsItIsByThen(t *testing.T) {
	r := openTestRuntime(t, `
local window
wraith.commands.create("open", function()
	window = wraith.windows.open(wraith.buffers.create({ lines = { "one", "two", "three" } }), { title = "before", width = 20 })
end)
wraith.commands.create("title", function() wraith.windows.configure(window, { title = "after" }) end)
wraith.commands.create("top", function() wraith.windows.configure(window, { cursor = { line = 0, column = 0 } }) end)
wraith.commands.create("strict", function() wraith.windows.configure(window, { title = "no" }, wraith.windows.get(window).revision) end)`)
	moved := 0
	// meanwhile runs a command and moves the cursor before its effects get to the workspace.
	meanwhile := func(name string) (SurfaceWindow, error) {
		t.Helper()
		result := submitManagerCommand(t, r, name, "")
		if result.Err != nil {
			t.Fatal(result.Err)
		}
		if windows := r.Surfaces().Index().Windows; len(windows) == 1 {
			window := windows[0]
			moved = 3 - max(1, window.Cursor.Line)
			window.Cursor = SurfacePosition{moved, 1}
			if _, err := r.Surfaces().HostApply(SurfaceMutation{Operation: "window.configure", ID: window.ID, Owner: "config", Expected: window.Revision, Window: &window}); err != nil {
				t.Fatal(err)
			}
		}
		var failed error
		for _, effect := range result.Effects {
			if _, err := r.Surfaces().Apply(effect.Data.(SurfaceMutation)); err != nil {
				failed = err
			}
		}
		return r.Surfaces().Index().Windows[0], failed
	}
	if _, err := meanwhile("open"); err != nil {
		t.Fatal(err)
	}
	if window, err := meanwhile("title"); err != nil || window.Title != "after" || window.Width != 20 || window.Cursor != (SurfacePosition{moved, 1}) {
		t.Errorf("the window is %+v, %v", window, err)
	}
	if window, err := meanwhile("top"); err != nil || window.Title != "after" || window.Cursor != (SurfacePosition{}) {
		t.Errorf("the cursor the page named is not taken: %+v, %v", window, err)
	}
	if window, err := meanwhile("strict"); err == nil || window.Title != "after" || window.Cursor.Line != moved {
		t.Errorf("an older revision was taken: %+v, %v", window, err)
	}
}
