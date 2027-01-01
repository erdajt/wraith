package plugin

import (
	"crypto/sha256"
	"encoding/hex"

	"github.com/erdajt/wraith/internal/diff"
	lua "github.com/yuin/gopher-lua"
)

// maxCompared bounds each of two texts a package compares, as their lines are all held at once.
const maxCompared = 1 << 20

// installText lets packages tell two texts apart without keeping them, and show what changed between them.
func (e *engine) installText(api *lua.LTable) {
	L := e.L
	text := L.NewTable()
	text.RawSetString("hash", L.NewFunction(func(L *lua.LState) int {
		sum := sha256.Sum256([]byte(L.CheckString(1)))
		L.Push(lua.LString(hex.EncodeToString(sum[:])))
		return 1
	}))
	text.RawSetString("diff", L.NewFunction(func(L *lua.LState) int {
		before, after := L.CheckString(1), L.CheckString(2)
		if max(len(before), len(after)) > maxCompared {
			L.RaiseError("text.diff compares texts of at most %d bytes", maxCompared)
		}
		hunks, added, removed := diff.Unified(before, after, 3)
		result := L.NewTable()
		result.RawSetString("text", lua.LString(hunks))
		result.RawSetString("added", lua.LNumber(added))
		result.RawSetString("removed", lua.LNumber(removed))
		L.Push(result)
		return 1
	}))
	api.RawSetString("text", text)
}
