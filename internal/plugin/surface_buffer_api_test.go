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

// TestTheLaterDrawingOfAPageStays although it was made before the workspace had taken in the earlier one. text the user
// can edit, a part of a text and styles alone are still refused.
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

	first, second, part, styles := run("draw", "first"), run("draw", "second"), run("part", ""), run("styles", "")
	if err := apply(append(first, second...)); err != nil {
		t.Fatal(err)
	}
	page, err := r.Surfaces().Buffer(opened[0].Argument)
	if err != nil || !slices.Equal(page.Lines, []string{"second", "end"}) || len(page.Spans) != 1 {
		t.Fatalf("the page shows %+v, %v", page, err)
	}
	mine, yours := run("notes", "mine"), run("notes", "yours")
	if err := apply(mine); err != nil {
		t.Fatal(err)
	}
	for name, effects := range map[string][]Effect{"a part": part, "styles": styles, "editable text": yours} {
		if err := apply(effects); err == nil || !strings.Contains(err.Error(), "expected revision") {
			t.Errorf("%s went ahead: %v", name, err)
		}
	}
}
