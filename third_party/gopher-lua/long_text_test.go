package lua

import "testing"

// TestLongTexts joins more values than the stack holds and replaces in texts of many matches, by text, table and function.
func TestLongTexts(t *testing.T) {
	L := NewState(Options{RegistrySize: 1024})
	defer L.Close()
	if err := L.DoString(`
local parts = {}
for i = 1, 100000 do parts[i] = i % 10 end
local joined = table.concat(parts, ",")
assert(#joined == 199999 and joined:sub(1, 6) == "1,2,3," and joined:sub(-3) == "9,0")
assert(table.concat({ "a", 1.5, "b" }, "-", 2) == "1.5-b" and table.concat({}) == "")
assert(not pcall(table.concat, { "a", {}, "b" }))

local bare, count = joined:gsub(",", "")
assert(#bare == 100000 and count == 99999)
assert(joined:gsub("%d", { ["1"] = "one", ["0"] = false }):sub(1, 7) == "one,2,3")
assert(joined:gsub("(%d),", function(digit) return digit == "2" and "" or nil end):sub(1, 6) == "1,3,4,")
assert(("abc"):gsub("", "-") == "-a-b-c-" and ("abc"):gsub("%w", "%0%0", 2) == "aabbc")
`); err != nil {
		t.Fatal(err)
	}
}
