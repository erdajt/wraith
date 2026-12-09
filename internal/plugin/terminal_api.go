package plugin

import lua "github.com/yuin/gopher-lua"

const terminalSendLimit = 64 << 10

// installTerminals lets an extension open a shell as a buffer and ask the host to act on one.
func (e *engine) installTerminals(api *lua.LTable) {
	L := e.L
	table, ok := api.RawGetString("terminals").(*lua.LTable)
	if !ok {
		table = L.NewTable()
		api.RawSetString("terminals", table)
	}
	table.RawSetString("open", L.NewFunction(func(L *lua.LState) int {
		var options struct {
			Name string `json:"name"`
			SurfaceTerminal
		}
		decodeTypedValue(L, L.OptTable(1, L.NewTable()), &options)
		buffer := SurfaceBuffer{Name: options.Name, Terminal: &options.SurfaceTerminal}
		id := e.reserveSurface("buffer")
		e.stageSurface(SurfaceMutation{Operation: "buffer.create", ID: id, Buffer: &buffer})
		L.Push(lua.LString(id))
		return 1
	}))
	for _, name := range []string{"restart", "share", "send"} {
		table.RawSetString(name, L.NewFunction(func(L *lua.LState) int {
			id := L.CheckString(1)
			buffer, err := e.previewSurfaces().Buffer(id)
			if err != nil || buffer.Terminal == nil {
				L.RaiseError("terminals.%s: %s is not a terminal buffer", name, id)
			}
			effect := Effect{Name: "terminal." + name, Argument: id}
			if name == "send" {
				text := L.CheckString(2)
				if len(text) == 0 || len(text) > terminalSendLimit {
					L.RaiseError("terminals.send takes 1 byte to 64 kib of input")
				}
				effect.Data = text
			}
			if name == "share" && L.GetTop() > 1 {
				window := L.CheckString(2)
				if _, err := e.previewSurfaces().Window(window); err != nil {
					L.RaiseError("terminals.share: %s is not a window", window)
				}
				effect.Data = window
			}
			e.emit(L, effect)
			return 0
		}))
	}
}
