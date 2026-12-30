package plugin

import (
	"crypto/sha256"
	"encoding/hex"

	lua "github.com/yuin/gopher-lua"
)

// installText lets packages tell two texts apart without keeping them.
func (e *engine) installText(api *lua.LTable) {
	L := e.L
	text := L.NewTable()
	text.RawSetString("hash", L.NewFunction(func(L *lua.LState) int {
		sum := sha256.Sum256([]byte(L.CheckString(1)))
		L.Push(lua.LString(hex.EncodeToString(sum[:])))
		return 1
	}))
	api.RawSetString("text", text)
}
