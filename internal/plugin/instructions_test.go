package plugin

import (
	"strings"
	"testing"
)

// TestInstructionsBelongToTheirPackageAndAreOrdered replaces a text only for the package that added it, leaves the old
// ones after a callback that fails, publishes nothing for one that is there, and takes those of a package away with it.
func TestInstructionsBelongToTheirPackageAndAreOrdered(t *testing.T) {
	r := openTestRuntime(t, `
package.preload.notes = function() return { setup = function()
 wraith.instructions.add("b", "notes b")
 wraith.instructions.add("a", "notes a")
 wraith.instructions.add("late", "notes late", { order = 500 })
 wraith.commands.create("again", function(ctx)
  wraith.instructions.add("a", ctx.argument)
  if ctx.argument == "fail" then error("no") end
 end, "add again", { arguments = true })
end } end
wraith.instructions.add("a", "own a")
wraith.instructions.add("first", "own first", { order = 0 })
wraith.plugins.load("notes")
for name, call in pairs({
 ["invalid id"] = function() wraith.instructions.add("Not An Id", "text") end,
 ["1 byte to 16 kib"] = function() wraith.instructions.add("c", " \n") end,
 ["to 16 kib"] = function() wraith.instructions.add("c", ("x"):rep(16385)) end,
 ["0 to 1000"] = function() wraith.instructions.add("c", "text", { order = 1001 }) end,
 ["exceed"] = function() for i = 1, 5 do wraith.instructions.add("big" .. i, ("x"):rep(16000)) end end,
}) do
 local ok, err = pcall(call)
 assert(not ok and tostring(err):find(name, 1, true), tostring(err))
end
for i = 1, 5 do wraith.instructions.remove("big" .. i) end
wraith.instructions.remove("b")
wraith.commands.create("drop", function() wraith.plugins.unload("notes") end)`)
	told := func() string {
		var all []string
		for _, i := range r.Manifest().Instructions {
			all = append(all, i.Text)
		}
		return strings.Join(all, ", ")
	}
	run := func(name, argument string) Result {
		entry, found := r.Manifest().LookupCommand(name)
		if !found {
			t.Fatalf("no command %s", name)
		}
		pending, err := r.Submit(entry.Binding.Callback, "", map[string]any{"argument": argument}, r.Manifest().Config)
		if err != nil {
			t.Fatal(err)
		}
		result := receiveResult(t, pending)
		if result.Manifest != nil {
			if err := r.Acknowledge(result.Revision, true); err != nil {
				t.Fatal(err)
			}
		}
		return result
	}

	want := "own first, own a, notes a, notes b, notes late"
	if got := told(); got != want {
		t.Fatalf("told %s", got)
	}
	if result := run("again", "notes a"); result.Err != nil || result.Manifest != nil {
		t.Fatalf("the same text was published again: %v", result.Err)
	}
	if result := run("again", "fail"); result.Err == nil || told() != want {
		t.Fatalf("%v, told %s", result.Err, told())
	}
	if result := run("again", "new a"); result.Err != nil || told() != strings.Replace(want, "notes a", "new a", 1) {
		t.Fatalf("%v, told %s", result.Err, told())
	}
	if result := run("drop", ""); result.Err != nil || told() != "own first, own a" {
		t.Fatalf("%v, left %s", result.Err, told())
	}
}
