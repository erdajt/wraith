package lua

import "testing"

// TestGenericForHead starts every loop with a generator, a state and a control value, however the head spells them.
func TestGenericForHead(t *testing.T) {
	for name, source := range map[string]string{
		"call in an expression": `for part in (text() .. ",c"):gmatch("%a") do seen = seen .. part end`,
		"call as an argument":   `for part in string.gmatch(text() .. ",c", "%a") do seen = seen .. part end`,
		"no control value":      `for _, part in next, { "a", "b", "c" } do seen = seen .. part end`,
		"one name":              `for index in next, { 1, 2, 3 } do seen = seen .. string.char(96 + index) end`,
		"all three values":      `for _, part in next, { "x", "a", "b", "c" }, 1 do seen = seen .. part end`,
		"more names":            `for _, part, none in ipairs({ "a", "b", "c" }) do assert(none == nil) seen = seen .. part end`,
		"values left over":      `for _, part in next, { "a", "b", "c" }, nil, text() do seen = seen .. part end`,
		"inside another loop":   `for part in text():gmatch("%a") do for _, one in next, { part } do seen = seen .. one end end seen = seen .. "c"`,
	} {
		t.Run(name, func(t *testing.T) {
			L := NewState()
			defer L.Close()
			if err := L.DoString(`local seen = "" local function text() return "a,b" end ` + source + ` assert(seen == "abc", seen)`); err != nil {
				t.Fatal(err)
			}
		})
	}
}
