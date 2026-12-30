package plugin

import (
	"encoding/json"
	"strings"

	lua "github.com/yuin/gopher-lua"
)

// StatusValue is what a package publishes under a key of its own beside the status of the workspace. one with a header
// tone is drawn in the workspace's own header as well.
type StatusValue struct {
	Text   string          `json:"text"`
	Data   json.RawMessage `json:"data,omitempty"`
	Header string          `json:"header,omitempty"`
}

// maxStatusValue bounds one value: every callback of every package is given all of them.
const maxStatusValue = 1 << 10

// installStatus lets a package publish values. what is set during setup is published once the workspace is ready.
func (e *engine) installStatus(api *lua.LTable) {
	publish := func(L *lua.LState, effect Effect) {
		if !gateName.MatchString(effect.Argument) {
			L.RaiseError("invalid status key: %s", effect.Argument)
		}
		if !e.setup {
			e.emit(L, effect)
			return
		}
		if err := L.CallByParam(lua.P{Fn: api.RawGetString("schedule"), NRet: 0, Protect: true}, L.NewFunction(func(L *lua.LState) int {
			e.emit(L, effect)
			return 0
		})); err != nil {
			L.RaiseError("status.set: %v", err)
		}
	}
	api.RawSetString("status", e.L.SetFuncs(e.L.NewTable(), map[string]lua.LGFunction{
		"set": func(L *lua.LState) int {
			var value StatusValue
			decodeTypedValue(L, L.CheckTable(2), &value)
			if len(value.Text)+len(value.Data) > maxStatusValue || strings.ContainsAny(value.Text, "\r\n") {
				L.RaiseError("a status value is one line of text and data, together at most %d bytes", maxStatusValue)
			}
			if value.Header != "" && value.Header != "second" && value.Header != "warn" {
				L.RaiseError("the header of a status value is second or warn")
			}
			publish(L, Effect{Name: "status.set", Argument: L.CheckString(1), Data: value})
			return 0
		},
		"clear": func(L *lua.LState) int {
			publish(L, Effect{Name: "status.clear", Argument: L.CheckString(1)})
			return 0
		},
	}))
}
