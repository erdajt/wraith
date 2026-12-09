package plugin

import (
	"regexp"

	lua "github.com/yuin/gopher-lua"
)

var blockID = regexp.MustCompile(`^\d{1,7}:\d{1,4}$`)

// installBlocks lets an extension ask the host to edit, run or show a command the assistant suggested.
func (e *engine) installBlocks(api *lua.LTable) {
	L := e.L
	table, ok := api.RawGetString("blocks").(*lua.LTable)
	if !ok {
		table = L.NewTable()
		api.RawSetString("blocks", table)
	}
	table.RawSetString("act", L.NewFunction(func(L *lua.LState) int {
		id, action := L.CheckString(1), L.CheckString(2)
		if !blockID.MatchString(id) {
			L.RaiseError("blocks.act: %q is not a block id from blocks.list", id)
		}
		if action != "edit" && action != "run" && action != "view" {
			L.RaiseError("blocks.act: the action is edit, run or view")
		}
		e.emit(L, Effect{Name: "blocks.act", Argument: id, Data: action})
		return 0
	}))
}
