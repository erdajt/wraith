package plugin

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	lua "github.com/yuin/gopher-lua"
)

// luaCompletionItems builds a result table in Go, so large payloads cost the callback budget nothing to construct.
func luaCompletionItems(e *engine, items []CompletionItem) *lua.LTable {
	list := e.L.NewTable()
	for _, item := range items {
		entry := e.L.NewTable()
		entry.RawSetString("text", lua.LString(item.Text))
		entry.RawSetString("from", lua.LNumber(item.From))
		entry.RawSetString("to", lua.LNumber(item.To))
		if item.Label != nil {
			entry.RawSetString("label", lua.LString(*item.Label))
		}
		if item.Detail != nil {
			entry.RawSetString("detail", lua.LString(*item.Detail))
		}
		list.Append(entry)
	}
	return list
}

// finishCompletionValue runs one request whose completer finishes with a value the test built.
func finishCompletionValue(t *testing.T, e *engine, r *Runtime, request InvocationRequest, value lua.LValue) (*Invocation, Result) {
	t.Helper()
	e.L.SetGlobal("reply_value", value)
	return runCompletionScript(t, e, r, request, `wraith.invocation.finish(ctx.invocation.id, reply_value)`)
}

// TestCompletionReplyLimitsItemCount refuses the 129th entry before reading any of them.
// malformed entries tell the two checks apart: within the limit an entry is refused, past it the count is.
func TestCompletionReplyLimitsItemCount(t *testing.T) {
	e, r, request := completionActorFixture(t, scriptedCompleter, "")
	const limit = "completion item limit exceeded"
	valid := func(count int) []CompletionItem {
		items := make([]CompletionItem, count)
		for index := range items {
			items[index] = CompletionItem{Text: fmt.Sprint("item", index), From: 7, To: 17}
		}
		return items
	}
	malformed := func(count int) *lua.LTable {
		list := e.L.NewTable()
		for range count {
			list.Append(lua.LString("malformed"))
		}
		return list
	}

	t.Run("128 items", func(t *testing.T) {
		call, result := finishCompletionValue(t, e, r, request, luaCompletionItems(e, valid(128)))
		requireCompletionItems(t, r, call, result, request.Completion.Query, valid(128))
	})
	t.Run("129 items", func(t *testing.T) {
		call, result := finishCompletionValue(t, e, r, request, luaCompletionItems(e, valid(129)))
		requireCompletionFailure(t, call, result, limit)
	})
	t.Run("128 malformed entries", func(t *testing.T) {
		call, result := finishCompletionValue(t, e, r, request, malformed(128))
		requireCompletionFailure(t, call, result, "completion items require plain tables")
	})
	t.Run("129 malformed entries", func(t *testing.T) {
		call, result := finishCompletionValue(t, e, r, request, malformed(129))
		requireCompletionFailure(t, call, result, limit)
	})
}

// TestCompletionReplyLimitsPresentationText applies the native byte limits to Lua strings.
func TestCompletionReplyLimitsPresentationText(t *testing.T) {
	e, r, request := completionActorFixture(t, scriptedCompleter, "")
	for _, test := range []struct {
		field string
		size  int
		valid bool
	}{
		{"text", 1024, true}, {"text", 1025, false},
		{"label", 512, true}, {"label", 513, false},
		{"detail", 512, true}, {"detail", 513, false},
	} {
		t.Run(fmt.Sprint(test.field, test.size), func(t *testing.T) {
			value := strings.Repeat("x", test.size)
			item := CompletionItem{Text: "x", From: 7, To: 17}
			switch test.field {
			case "text":
				item.Text = value
			case "label":
				item.Label = &value
			case "detail":
				item.Detail = &value
			}
			call, result := finishCompletionValue(t, e, r, request, luaCompletionItems(e, []CompletionItem{item}))
			if !test.valid {
				requireCompletionFailure(t, call, result, "invalid completion presentation text")
				return
			}
			requireCompletionItems(t, r, call, result, request.Completion.Query, []CompletionItem{item})
		})
	}
}

// TestCompletionReplyLimitsEncodedSize measures the canonical array, not the Lua table.
// every text byte is one encoded byte, so trimming the fixture's last item lands on the exact size.
func TestCompletionReplyLimitsEncodedSize(t *testing.T) {
	e, r, request := completionActorFixture(t, scriptedCompleter, "")
	sized := func(size int) []CompletionItem {
		t.Helper()
		items := make([]CompletionItem, 63)
		for index := range items {
			items[index] = CompletionItem{Text: strings.Repeat("x", 1024), From: 7, To: 17}
		}
		encoded, err := json.Marshal(items)
		if err != nil {
			t.Fatal(err)
		}
		items[62].Text = items[62].Text[:1024-(len(encoded)-size)]
		if encoded, err = json.Marshal(items); err != nil || len(encoded) != size {
			t.Fatalf("fixture encoded %d bytes, want %d: %v", len(encoded), size, err)
		}
		return items
	}

	t.Run("65536 bytes", func(t *testing.T) {
		items := sized(65536)
		call, result := finishCompletionValue(t, e, r, request, luaCompletionItems(e, items))
		requireCompletionItems(t, r, call, result, request.Completion.Query, items)
	})
	t.Run("65537 bytes", func(t *testing.T) {
		call, result := finishCompletionValue(t, e, r, request, luaCompletionItems(e, sized(65537)))
		requireCompletionFailure(t, call, result, "completion result exceeds 65536 bytes")
	})
}
