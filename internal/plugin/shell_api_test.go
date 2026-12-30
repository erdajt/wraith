package plugin

import (
	"testing"

	lua "github.com/yuin/gopher-lua"
)

// TestAPackageReadsAndWritesShellSource walks a command as a package would, puts a value into it by its position, and
// hears why when nothing certain can be said.
func TestAPackageReadsAndWritesShellSource(t *testing.T) {
	L := lua.NewState()
	defer L.Close()
	api := L.NewTable()
	L.SetGlobal("wraith", api)
	(&engine{L: L}).installShell(api)
	source := `
local shell = wraith.shell
local source = 'B[2]=x; A=1 cp "$HOME/x" "@T" $(date) >> log'
local read = assert(shell.parse(source))
assert(read.simple and #read.commands == 3)
local cp = read.commands[2]
assert(not cp.inner and read.commands[3].inner and read.commands[3].words[1].text == "date")
assert(#cp.words == 4 and cp.words[1].text == "cp" and cp.words[1].pattern == "cp")
assert(cp.words[2].text == nil and cp.words[2].pattern == "$HOME/x")
assert(cp.words[4].text == nil and cp.words[4].pattern == nil)
assert(cp.assignments[1].name == "A" and cp.assignments[1].value.text == "1")
local element = read.commands[1]
assert(#element.words == 0 and element.assignments[1].name == "B" and element.assignments[1].value == nil)
assert(cp.redirects[1].op == ">>" and cp.redirects[1].target.text == "log")

local word = cp.words[3]
assert(source:sub(word.first, word.last) == '"@T"')
local filled = source:sub(1, word.first - 1) .. shell.quote("it's here") .. source:sub(word.last + 1)
assert(shell.parse(filled).commands[2].words[3].text == "it's here", filled)
assert(shell.quote("80") == "'80'" and shell.quote("a.txt") == "a.txt")

local nothing, why = shell.parse("echo (")
assert(nothing == nil and #why > 0)
local windows = "cat > f <<A\r\nx\r\nA\r\n"
assert(shell.parse(windows) == nil and shell.outline(windows).commands[1].redirects[1].target.text == "f")
assert(shell.outline("echo (") == nil and shell.outline(("x "):rep(70000)) == nil)
assert(shell.outline(("a\n"):rep(8000)) and shell.outline(("a\n"):rep(8500)) == nil)
nothing, why = shell.quote("a\0b")
assert(nothing == nil and why:find("null byte"))
assert(#shell.parse("").commands == 0)`
	if err := L.DoString(source); err != nil {
		t.Fatal(err)
	}
}
