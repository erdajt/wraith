package plugin

import (
	"strings"
	"testing"
)

// shapeCase is a Lua expression for a finish value and the error that must refuse it.
// expressions may use item, a valid entry declared ahead of them.
type shapeCase struct{ name, source, message string }

// refuseCompletionShapes catches each refusal in Lua and then fails the request itself.
// the caught message and the single remaining reply prove the malformed value staged nothing.
func refuseCompletionShapes(t *testing.T, cases []shapeCase) {
	t.Helper()
	e, r, request := completionActorFixture(t, scriptedCompleter, "")
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			call, result := runCompletionScript(t, e, r, request, `
local item = { text = "x", from = 7, to = 7 }
local ok, message = pcall(wraith.invocation.finish, ctx.invocation.id, `+test.source+`)
shape_error = ok and "accepted" or tostring(message)
if not ok then
	wraith.invocation.fail(ctx.invocation.id, "probe")
end`)
			if raised := luaText(e, "shape_error"); !strings.Contains(raised, "invocation.finish: "+test.message) {
				t.Fatalf("shape was not refused with %q: %q", test.message, raised)
			}
			requireCompletionProbe(t, r, call, result)
		})
	}
}

// TestCompletionReplyShapeRequiresPlainDenseList checks the list before any entry is read.
func TestCompletionReplyShapeRequiresPlainDenseList(t *testing.T) {
	const array, dense = "completion result requires a plain array of items", "completion result requires consecutive indexes from 1"
	refuseCompletionShapes(t, []shapeCase{
		{"string", `"items"`, array},
		{"number", `1`, array},
		{"boolean", `true`, array},
		{"function", `function() end`, array},
		{"list metatable", `setmetatable({ item }, {})`, array},
		{"indexed metatable", `setmetatable({}, { __index = { item } })`, array},
		{"sparse", `{ [1] = item, [3] = item }`, dense},
		{"hole", `{ item, nil, item }`, dense},
		{"zero index", `{ [0] = item }`, dense},
		{"negative index", `{ item, [-1] = item }`, dense},
		{"fractional index", `{ item, [1.5] = item }`, dense},
		{"mixed keys", `{ item, extra = item }`, dense},
		{"item as the list", `{ text = "x", from = 7, to = 7 }`, dense},
	})
}

// TestCompletionReplyShapeRequiresExactItems accepts only the item fields with their own Lua types.
func TestCompletionReplyShapeRequiresExactItems(t *testing.T) {
	const plain, fields, required = "completion items require plain tables", "completion items take text, from and to, with optional label and detail", "completion items require text, from and to"
	refuseCompletionShapes(t, []shapeCase{
		{"string entry", `{ "x" }`, plain},
		{"false entry", `{ item, false }`, plain},
		{"item metatable", `{ setmetatable({ text = "x", from = 7, to = 7 }, {}) }`, plain},
		{"unknown field", `{ { text = "x", from = 7, to = 7, kind = "file" } }`, fields},
		{"positional field", `{ { "x", text = "x", from = 7, to = 7 } }`, fields},
		{"empty item", `{ {} }`, required},
		{"missing text", `{ { from = 7, to = 7 } }`, required},
		{"missing from", `{ { text = "x", to = 7 } }`, required},
		{"missing to", `{ { text = "x", from = 7, label = "x", detail = "x" } }`, required},
		{"numeric text", `{ { text = 5, from = 7, to = 7 } }`, fields},
		{"boolean text", `{ { text = true, from = 7, to = 7 } }`, fields},
		{"numeric label", `{ { text = "x", from = 7, to = 7, label = 5 } }`, fields},
		{"table detail", `{ { text = "x", from = 7, to = 7, detail = {} } }`, fields},
		{"string offset", `{ { text = "x", from = "7", to = 7 } }`, fields},
		{"fractional offset", `{ { text = "x", from = 7, to = 7.5 } }`, fields},
		{"nan offset", `{ { text = "x", from = 0 / 0, to = 7 } }`, fields},
		{"infinite offset", `{ { text = "x", from = 7, to = math.huge } }`, fields},
		{"negative infinite offset", `{ { text = "x", from = -math.huge, to = 7 } }`, fields},
		{"offset past int32", `{ { text = "x", from = 7, to = 2 ^ 31 } }`, fields},
		{"offset below int32", `{ { text = "x", from = -(2 ^ 31), to = 7 } }`, fields},
	})
}

// TestCompletionReplyShapeAppliesQueryRules leaves ranges and text to the native codec, against the frozen query.
// the line is "/probe café tail": the argument starts at byte 7, é spans bytes 10 and 11, and the line ends at 17.
func TestCompletionReplyShapeAppliesQueryRules(t *testing.T) {
	const span, boundary, text = "invalid completion replacement range", "completion range is not a utf-8 boundary", "invalid completion presentation text"
	refuseCompletionShapes(t, []shapeCase{
		{"before the argument", `{ { text = "x", from = 6, to = 7 } }`, span},
		{"past the line", `{ { text = "x", from = 7, to = 18 } }`, span},
		{"inverted", `{ { text = "x", from = 9, to = 8 } }`, span},
		{"negative", `{ { text = "x", from = -1, to = 7 } }`, span},
		{"largest readable offset", `{ { text = "x", from = 7, to = 2 ^ 31 - 1 } }`, span},
		{"from inside a rune", `{ { text = "x", from = 11, to = 12 } }`, boundary},
		{"to inside a rune", `{ { text = "x", from = 10, to = 11 } }`, boundary},
		{"invalid utf-8 text", `{ { text = "\255", from = 7, to = 7 } }`, text},
		{"invalid utf-8 label", `{ { text = "x", from = 7, to = 7, label = "\255" } }`, text},
		{"control in text", `{ { text = "a\nb", from = 7, to = 7 } }`, text},
		{"nul in detail", `{ { text = "x", from = 7, to = 7, detail = "\0" } }`, text},
		{"valid item after an invalid one", `{ item, { text = "x", from = 6, to = 7 } }`, span},
	})
}

// TestCompletionReplyShapeAcceptsDenseTablesBuiltOutOfOrder reads indexes rather than construction order.
// this vm keeps every positive integer key in the array part, so out-of-order and cleared slots are the reachable cases.
func TestCompletionReplyShapeAcceptsDenseTablesBuiltOutOfOrder(t *testing.T) {
	e, r, request := completionActorFixture(t, scriptedCompleter, "")
	label := "second"
	items := []CompletionItem{{Text: "first", From: 7, To: 7}, {Text: "second", From: 7, To: 12, Label: &label}, {Text: "third", From: 13, To: 17}}
	for _, test := range []struct{ name, build string }{
		{"reverse assignment", `list[3], list[2], list[1] = third, second, first`},
		{"float indexes", `list[2.0], list[3.0], list[1.0] = second, third, first`},
		{"cleared trailing slot", "list[1], list[2], list[3], list[5] = first, second, third, third\nlist[5] = nil"},
		{"table.insert", "table.insert(list, second)\ntable.insert(list, 1, first)\ntable.insert(list, third)"},
	} {
		t.Run(test.name, func(t *testing.T) {
			call, result := runCompletionScript(t, e, r, request, `
local first, third = { text = "first", from = 7, to = 7 }, { text = "third", from = 13, to = 17 }
local second = { text = "second", from = 7, to = 12, label = "second" }
local list = {}
`+test.build+`
wraith.invocation.finish(ctx.invocation.id, list)`)
			requireCompletionItems(t, r, call, result, request.Completion.Query, items)
		})
	}
}
