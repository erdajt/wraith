package plugin

import (
	"strings"
	"testing"
)

// TestCompletionReplyRecoversFromCaughtErrors shows every refusal raises before staging anything.
func TestCompletionReplyRecoversFromCaughtErrors(t *testing.T) {
	e, r, request := completionActorFixture(t, scriptedCompleter, "")
	items := []CompletionItem{{Text: "kept", From: 7, To: 17}}
	for _, test := range []struct{ name, script string }{
		{"caught emit", `
assert(not pcall(reply.emit, id, { content = "partial" }))
reply.finish(id, kept)`},
		{"caught malformed finish", `
assert(not pcall(reply.finish, id, nil))
assert(not pcall(reply.finish, id, { { text = 5, from = 7, to = 7 } }))
assert(not pcall(reply.finish, id, { kept[1], { text = "x", from = 6, to = 7 } }))
reply.finish(id, kept)`},
		{"caught oversized failure", `
assert(not pcall(reply.fail, id, string.rep("x", 4097)))
reply.finish(id, kept)`},
		{"caught duplicate", `
reply.finish(id, kept)
assert(not pcall(reply.finish, id, {}))
assert(not pcall(reply.fail, id, "late"))
assert(not pcall(reply.emit, id, {}))`},
	} {
		t.Run(test.name, func(t *testing.T) {
			call, result := runCompletionScript(t, e, r, request, `
local reply, id = wraith.invocation, ctx.invocation.id
local kept = { { text = "kept", from = 7, to = 17 } }`+test.script)
			requireCompletionItems(t, r, call, result, request.Completion.Query, items)
		})
	}

	// after a staged failure the first reply still wins, so the only valid ending is to stop.
	t.Run("caught duplicate after failure", func(t *testing.T) {
		call, result := runCompletionScript(t, e, r, request, `
local reply, id = wraith.invocation, ctx.invocation.id
reply.fail(id, "probe")
assert(not pcall(reply.finish, id, {}))
assert(not pcall(reply.fail, id, "late"))`)
		requireCompletionProbe(t, r, call, result)
	})
}

// TestCompletionReplyConflictRestoresOnlyNestedCall sends replies from another package's export.
// the export answers under the same request, and its failed call takes only its own effects with it.
func TestCompletionReplyConflictRestoresOnlyNestedCall(t *testing.T) {
	e, r, request := completionActorFixture(t, scriptedCompleter, `
package.preload.helper = function()
	return {
		setup = function() end,
		reply = function(id, value)
			wraith.notify("inner")
			wraith.invocation.finish(id, value)
		end,
	}
end
wraith.plugins.load("helper")
`)
	notices := func(result Result) string {
		var seen []string
		for _, effect := range result.Effects {
			if effect.Name == "notify" {
				seen = append(seen, effect.Argument)
			}
		}
		return strings.Join(seen, ",")
	}

	t.Run("duplicate", func(t *testing.T) {
		call, result := runCompletionScript(t, e, r, request, `
local reply, id = wraith.invocation, ctx.invocation.id
wraith.notify("outer")
reply.finish(id, { { text = "outer", from = 7, to = 17 } })
local ok, message = pcall(wraith.plugins.call, "helper", "reply", id, {})
nested_error = ok and "accepted" or tostring(message)
wraith.notify("after")`)
		if raised := luaText(e, "nested_error"); !strings.Contains(raised, "command completion already has a terminal reply") {
			t.Fatalf("nested export replaced the staged reply: %q", raised)
		}
		if notices(result) != "outer,after" || len(result.Effects) != 3 {
			t.Fatalf("failed nested call did not restore exactly its own effects: %+v", result.Effects)
		}
		requireCompletionItems(t, r, call, result, request.Completion.Query, []CompletionItem{{Text: "outer", From: 7, To: 17}})
	})

	t.Run("malformed then valid", func(t *testing.T) {
		call, result := runCompletionScript(t, e, r, request, `
local reply, id = wraith.invocation, ctx.invocation.id
wraith.notify("outer")
local ok, message = pcall(wraith.plugins.call, "helper", "reply", id, { { text = 5, from = 7, to = 7 } })
nested_error = ok and "accepted" or tostring(message)
wraith.plugins.call("helper", "reply", id, { { text = "inner", from = 7, to = 17 } })
assert(not pcall(reply.finish, id, {}))`)
		if raised := luaText(e, "nested_error"); !strings.Contains(raised, "completion items take text, from and to") {
			t.Fatalf("nested export used a wider codec: %q", raised)
		}
		if notices(result) != "outer,inner" || len(result.Effects) != 3 {
			t.Fatalf("nested calls did not keep exactly the successful one: %+v", result.Effects)
		}
		requireCompletionItems(t, r, call, result, request.Completion.Query, []CompletionItem{{Text: "inner", From: 7, To: 17}})
	})
}
