package plugin

import (
	"strings"
	"testing"

	lua "github.com/yuin/gopher-lua"
)

// TestPackagesReadTextAsWraithDoes gives a package the diff and the blocks the conversation shows, within its bounds.
func TestPackagesReadTextAsWraithDoes(t *testing.T) {
	L := lua.NewState()
	defer L.Close()
	api := L.NewTable()
	L.SetGlobal("wraith", api)
	L.SetGlobal("full", lua.LString(strings.Repeat("a\n", maxText/2)))
	(&engine{L: L}).installText(api)
	source := `
local change = wraith.text.diff("one\ntwo\nthree\n", "one\n2\nthree\nfour\n", { context = 0 })
assert(change.text == "@@ -2,1 +2,1 @@\n-two\n+2\n@@ -3,0 +4,1 @@\n+four", string.format("%q", change.text))
assert(change.added == 2 and change.removed == 1)
assert(wraith.text.diff("same", "same").text == "")
assert(wraith.text.diff("a\nb\nc\nd\ne\n", "a\nb\nc\nd\nE\n").text:find("^@@ %-2,4 %+2,4 @@"))
assert(wraith.text.diff(full, full).added == 0)

local blocks = wraith.text.fences("see\n` + "```SQL title\\nselect 1;\\n```\\n~~~\\nplain\\n~~~\\n```sh\\nopen" + `")
assert(#blocks == 2)
assert(blocks[1].language == "sql" and blocks[1].text == "select 1;\n" and blocks[1].first == 2 and blocks[1].last == 4)
assert(blocks[2].language == "text" and blocks[2].first == 5 and blocks[2].last == 7)

for what, call in pairs({
  ["1 mib"] = function() wraith.text.diff("", full .. "b") end,
  ["1 mib "] = function() wraith.text.fences(full .. "b") end,
  ["only option"] = function() wraith.text.diff("", "", { lines = 1 }) end,
  ["between 0 and 100"] = function() wraith.text.diff("", "", { context = 101 }) end,
  ["whole number"] = function() wraith.text.diff("", "", { context = 1.5 }) end,
  ["more than 1000"] = function() wraith.text.fences(("` + "```\\n```\\n" + `"):rep(1001)) end,
}) do
  local ok, err = pcall(call)
  assert(not ok and err:find(what:gsub("%s+$", ""), 1, true), what .. ": " .. tostring(err))
end`
	if err := L.DoString(source); err != nil {
		t.Fatal(err)
	}
}
