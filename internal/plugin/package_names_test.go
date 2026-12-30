package plugin

import (
	"strings"
	"testing"
)

// TestAPackageIsKnownByOneName that no other loaded package has, whatever its module is called.
func TestAPackageIsKnownByOneName(t *testing.T) {
	r := openTestRuntime(t, `
for _, module in ipairs({ "mine.notes", "notes", "other" }) do
 package.preload[module] = function() return { setup = function() wraith.commands.create(module:gsub("%p", ""), function() end) end } end
end
wraith.plugins.load("mine.notes", {}, { name = "notes" })
for module, name in pairs({ notes = "notes", other = "No Name" }) do
 local loaded, why = pcall(wraith.plugins.load, module, {}, { name = name })
 assert(not loaded, module)
 assert(tostring(why):find(module == "notes" and "mine.notes is already called notes: give one" or "lowercase letters", 1, true), why)
end
wraith.plugins.load("other")
assert(table.concat(wraith.plugins.list(), " ") == "mine.notes other")`)
	var owners []string
	for _, command := range r.Manifest().Commands {
		owners = append(owners, PackageOf(command.Owner))
	}
	if got := strings.Join(owners, " "); got != "notes other" {
		t.Fatal(got)
	}
}
