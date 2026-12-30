package plugin

import (
	"fmt"
	"strings"
	"testing"
)

// requireCompletionItems checks the single staged finish byte for byte, commits it and reads the terminal reply.
func requireCompletionItems(t *testing.T, r *Runtime, call *Invocation, result Result, query CompletionQuery, items []CompletionItem) {
	t.Helper()
	want, err := EncodeCompletionItems(query, items)
	if err != nil {
		t.Fatal(err)
	}
	replies := completionReplies(result)
	if result.Err != nil || len(replies) != 1 || replies[0].ID != call.ID || replies[0].Kind != "finish" || string(replies[0].Data) != string(want) {
		t.Fatalf("completion did not stage exactly its canonical items: %+v, want %s", result, want)
	}
	commitCompletionReplies(t, r, result)
	if event := receiveCompletionTerminal(t, call); event.Error != "" || string(event.Data) != string(want) {
		t.Fatalf("committed items differ from the staged reply: %+v, want %s", event, want)
	}
}

// requireCompletionFailure checks an uncaught reply error: nothing is staged and the request fails once with that
// cause.
func requireCompletionFailure(t *testing.T, call *Invocation, result Result, message string) {
	t.Helper()
	if result.Err == nil || !strings.Contains(result.Err.Error(), message) || len(result.Effects) != 0 {
		t.Fatalf("invalid reply did not fail its callback with %q: %+v", message, result)
	}
	if event := receiveCompletionTerminal(t, call); !strings.Contains(event.Error, message) || len(event.Data) != 0 {
		t.Fatalf("invalid reply did not fail its request with %q: %+v", message, event)
	}
}

// requireCompletionProbe checks that the completer's own failure is the only reply and that it commits.
func requireCompletionProbe(t *testing.T, r *Runtime, call *Invocation, result Result) {
	t.Helper()
	replies := completionReplies(result)
	if result.Err != nil || len(replies) != 1 || replies[0].ID != call.ID || replies[0].Kind != "fail" || replies[0].Error != "probe" {
		t.Fatalf("completer did not stage only its own failure: %+v", result)
	}
	commitCompletionReplies(t, r, result)
	if event := receiveCompletionTerminal(t, call); event.Error != "probe" || len(event.Data) != 0 {
		t.Fatalf("completer's failure did not settle its request: %+v", event)
	}
}

// TestCompletionReplyFinishesWithCanonicalItems stages Lua-written results exactly as the native codec encodes them.
func TestCompletionReplyFinishesWithCanonicalItems(t *testing.T) {
	e, r, request := completionActorFixture(t, scriptedCompleter, "")
	label, detail, longer, empty := "Tail", "last word", "日本語", ""
	for _, test := range []struct {
		name, source string
		items        []CompletionItem
	}{
		{"empty", `{}`, []CompletionItem{}},
		{"one item", `{ { text = "cafés", from = 7, to = 12 } }`, []CompletionItem{{Text: "cafés", From: 7, To: 12}}},
		{
			"label and detail", `{ { text = "tail", from = 13, to = 17, label = "Tail", detail = "last word" } }`,
			[]CompletionItem{{Text: "tail", From: 13, To: 17, Label: &label, Detail: &detail}},
		},
		{
			"empty label and detail", `{ { text = "x", from = 17, to = 17, label = "", detail = "" } }`,
			[]CompletionItem{{Text: "x", From: 17, To: 17, Label: &empty, Detail: &empty}},
		},
		{"deletion", `{ { text = "", from = 7, to = 17 } }`, []CompletionItem{{From: 7, To: 17}}},
		{
			"multibyte offsets", `{ { text = "è", from = 10, to = 12 }, { text = "日本", from = 12, to = 12, label = "日本語" } }`,
			[]CompletionItem{{Text: "è", From: 10, To: 12}, {Text: "日本", From: 12, To: 12, Label: &longer}},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			call, result := runCompletionScript(t, e, r, request, "wraith.invocation.finish(ctx.invocation.id, "+test.source+")")
			requireCompletionItems(t, r, call, result, request.Completion.Query, test.items)
		})
	}
}

// TestCompletionReplyRefusesInvalidReplies leaves each error uncaught, so the request fails once with its cause.
func TestCompletionReplyRefusesInvalidReplies(t *testing.T) {
	e, r, request := completionActorFixture(t, scriptedCompleter, "")
	const array, stream, terminal = "completion result requires a plain array of items", "command completion cannot emit streaming replies", "command completion already has a terminal reply"
	for _, test := range []struct{ name, script, message string }{
		{"finish nil", `reply.finish(id, nil)`, array},
		{"finish without a value", `reply.finish(id)`, array},
		{"emit", `reply.emit(id, {})`, stream},
		{"emit after finish", "reply.finish(id, {})\nreply.emit(id, {})", stream},
		{"finish then finish", "reply.finish(id, {})\nreply.finish(id, {})", terminal},
		{"finish then fail", "reply.finish(id, {})\nreply.fail(id, \"late\")", terminal},
		{"fail then finish", "reply.fail(id, \"early\")\nreply.finish(id, {})", terminal},
		{"fail then fail", "reply.fail(id, \"early\")\nreply.fail(id, \"late\")", terminal},
		{"empty failure", `reply.fail(id, "")`, "invocation failure requires a message within 4096 bytes"},
	} {
		t.Run(test.name, func(t *testing.T) {
			call, result := runCompletionScript(t, e, r, request, "local reply, id = wraith.invocation, ctx.invocation.id\n"+test.script)
			requireCompletionFailure(t, call, result, test.message)
		})
	}
}

// TestCompletionReplyBoundsFailureMessages keeps the generic failure limit for completion requests.
func TestCompletionReplyBoundsFailureMessages(t *testing.T) {
	e, r, request := completionActorFixture(t, scriptedCompleter, "")
	for _, size := range []int{1, 4096, 4097} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			message := strings.Repeat("x", size)
			setLuaText(e, "reply_value", message)
			call, result := runCompletionScript(t, e, r, request, `wraith.invocation.fail(ctx.invocation.id, reply_value)`)
			if size > 4096 {
				requireCompletionFailure(t, call, result, "invocation failure requires a message within 4096 bytes")
				return
			}
			replies := completionReplies(result)
			if result.Err != nil || len(replies) != 1 || replies[0].Kind != "fail" || replies[0].Error != message || len(replies[0].Data) != 0 {
				t.Fatalf("failure within the limit was not staged as written: %+v", result)
			}
			commitCompletionReplies(t, r, result)
			if event := receiveCompletionTerminal(t, call); event.Error != message || len(event.Data) != 0 {
				t.Fatalf("failure within the limit did not settle its request: %d bytes", len(event.Error))
			}
		})
	}
}

// TestCompletionReplyRulesBindInheritedCallbacks runs a scheduled callback under the request's ambient id.
// it never received a typed start, yet it answers for the same frozen query.
func TestCompletionReplyRulesBindInheritedCallbacks(t *testing.T) {
	e, r, request := completionActorFixture(t, `function(ctx)
	completer_runs = (completer_runs or 0) + 1
	local reply, id = wraith.invocation, ctx.invocation.id
	wraith.schedule(function()
		inherited_runs = (inherited_runs or 0) + 1
		local _, emitted = pcall(reply.emit, id, {})
		local _, malformed = pcall(reply.finish, id, { { text = 5, from = 7, to = 7 } })
		reply.finish(id, { { text = "later", from = 7, to = 17 } })
		local _, repeated = pcall(reply.fail, id, "again")
		inherited_errors = table.concat({ tostring(emitted), tostring(malformed), tostring(repeated) }, "\n")
	end)
	held_handle = reply.defer(id, function() end)
end`, "")
	call, err := r.BeginInvocation(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	defer call.Close()
	result := invokeQueued(t, e, r, claimCompletion(t, e, r, nil))
	receipt := ""
	for _, effect := range result.Effects {
		if effect.Name == "schedule.callback" && effect.Invocation == call.ID {
			receipt = effect.Argument
		}
	}
	if result.Err != nil || result.Manifest == nil || receipt == "" || receipt == luaText(e, "held_handle") {
		t.Fatalf("completer did not hold its request and schedule a callback: %+v", result)
	}
	publishDeferredResult(t, e, r, true, nil)

	scheduled := invokeDeferredRequest(t, e, r, receipt, call.ID, nil)
	raised := strings.Split(luaText(e, "inherited_errors"), "\n")
	if scheduled.Invocation != call.ID || luaCount(e, "inherited_runs") != 1 || len(raised) != 3 {
		t.Fatalf("scheduled callback did not run under the request: %+v", scheduled)
	}
	for index, message := range []string{"command completion cannot emit streaming replies", "completion items take text, from and to", "command completion already has a terminal reply"} {
		if !strings.Contains(raised[index], message) {
			t.Fatalf("inherited callback escaped %q: %q", message, raised[index])
		}
	}
	requireCompletionItems(t, r, call, scheduled, request.Completion.Query, []CompletionItem{{Text: "later", From: 7, To: 17}})
}
