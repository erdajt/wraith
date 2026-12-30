package plugin

import (
	"crypto/sha256"
	"encoding/hex"

	"github.com/erdajt/wraith/internal/diff"
	"github.com/erdajt/wraith/internal/editor"
	lua "github.com/yuin/gopher-lua"
)

const (
	maxText   = 1 << 20
	maxFences = 1000
)

// installText gives packages what wraith itself reads and compares texts with.
func (e *engine) installText(api *lua.LTable) {
	L := e.L
	text := L.NewTable()
	text.RawSetString("diff", L.NewFunction(func(L *lua.LState) int {
		before, after := checkText(L, 1), checkText(L, 2)
		context := 3
		if options := L.OptTable(3, nil); options != nil {
			options.ForEach(func(key, value lua.LValue) {
				lines, ok := value.(lua.LNumber)
				if key != lua.LString("context") || !ok || lines < 0 || lines > 100 || lines != lua.LNumber(int(lines)) {
					L.RaiseError("text.diff: the only option is context, a whole number between 0 and 100")
				}
				context = int(lines)
			})
		}
		hunks, added, removed := diff.Unified(before, after, context)
		result := L.NewTable()
		result.RawSetString("text", lua.LString(hunks))
		result.RawSetString("added", lua.LNumber(added))
		result.RawSetString("removed", lua.LNumber(removed))
		L.Push(result)
		return 1
	}))
	text.RawSetString("fences", L.NewFunction(func(L *lua.LState) int {
		blocks := editor.Blocks(checkText(L, 1))
		if len(blocks) > maxFences {
			L.RaiseError("text.fences: the text has more than %d blocks", maxFences)
		}
		result := L.CreateTable(len(blocks), 0)
		for _, block := range blocks {
			entry := L.NewTable()
			entry.RawSetString("language", lua.LString(block.Language))
			entry.RawSetString("text", lua.LString(block.Text))
			entry.RawSetString("first", lua.LNumber(block.First))
			entry.RawSetString("last", lua.LNumber(block.Last))
			result.Append(entry)
		}
		L.Push(result)
		return 1
	}))
	text.RawSetString("hash", L.NewFunction(func(L *lua.LState) int {
		sum := sha256.Sum256([]byte(L.CheckString(1)))
		L.Push(lua.LString(hex.EncodeToString(sum[:])))
		return 1
	}))
	api.RawSetString("text", text)
}

// checkText returns a text argument of at most a megabyte.
func checkText(L *lua.LState, index int) string {
	text := L.CheckString(index)
	if len(text) > maxText {
		L.RaiseError("the text exceeds 1 mib")
	}
	return text
}
