package plugin

import (
	"fmt"
	"testing"
)

// TestCompletionReturnSettlesWithCanonicalItems stages a returned array as the request's single finish.
func TestCompletionReturnSettlesWithCanonicalItems(t *testing.T) {
	e, r, request := completionActorFixture(t, scriptedCompleter, "")
	label, detail := "Tail", "last word"
	many := make([]CompletionItem, 128)
	for index := range many {
		many[index] = CompletionItem{Text: fmt.Sprint("item", index), From: 7, To: 17}
	}
	e.L.SetGlobal("reply_value", luaCompletionItems(e, many))

	for _, test := range []struct {
		name, script string
		items        []CompletionItem
	}{
		{"empty", `return {}`, []CompletionItem{}},
		{
			"items", `return {
	{ text = "cafés", from = 7, to = 12 },
	{ text = "tail", from = 13, to = 17, label = "Tail", detail = "last word" },
}`,
			[]CompletionItem{{Text: "cafés", From: 7, To: 12}, {Text: "tail", From: 13, To: 17, Label: &label, Detail: &detail}},
		},
		{"later values ignored", `return { { text = "kept", from = 7, to = 17 } }, "ignored", { { text = 5 } }`, []CompletionItem{{Text: "kept", From: 7, To: 17}}},
		{"after other work", "wraith.notify(\"working\")\nreturn { { text = \"kept\", from = 7, to = 17 } }", []CompletionItem{{Text: "kept", From: 7, To: 17}}},
		{"item limit", `return reply_value`, many},
	} {
		t.Run(test.name, func(t *testing.T) {
			top := e.L.GetTop()
			call, result := runCompletionScript(t, e, r, request, test.script)
			if e.L.GetTop() != top || result.Manifest != nil {
				t.Fatalf("collecting the return left stack or registry state: %d values, %+v", e.L.GetTop()-top, result)
			}
			requireCompletionItems(t, r, call, result, request.Completion.Query, test.items)
		})
	}
}

// TestCompletionReturnRejectsMalformedTables reads a return through the same strict reader as an explicit finish.
// the callback fails as a whole, so the registry changes it made before returning are restored.
func TestCompletionReturnRejectsMalformedTables(t *testing.T) {
	e, r, request := completionActorFixture(t, scriptedCompleter, "")
	for _, test := range []struct{ name, value, message string }{
		{"string", `"items"`, "completion result requires a plain array of items"},
		{"false", `false`, "completion result requires a plain array of items"},
		{"metatable", `setmetatable({}, {})`, "completion result requires a plain array of items"},
		{"sparse", `{ [2] = { text = "x", from = 7, to = 7 } }`, "completion result requires consecutive indexes from 1"},
		{"numeric text", `{ { text = 5, from = 7, to = 7 } }`, "completion items take text, from and to"},
		{"range", `{ { text = "x", from = 6, to = 7 } }`, "invalid completion replacement range"},
	} {
		t.Run(test.name, func(t *testing.T) {
			top, functions := e.L.GetTop(), len(e.functions)
			call, result := runCompletionScript(t, e, r, request, `
wraith.commands.create("leaked", function() end)
wraith.notify("leaked")
return `+test.value)
			requireCompletionFailure(t, call, result, "command completion: "+test.message)
			if _, leaked := e.manifest.LookupCommand("leaked"); leaked || len(e.functions) != functions || e.rollback != nil || e.L.GetTop() != top {
				t.Fatal("malformed return kept registry or stack state")
			}
		})
	}
}
