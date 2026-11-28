package plugin

import (
	"encoding/hex"
	"strings"

	"github.com/erdajt/wraith/internal/keymap"
	lua "github.com/yuin/gopher-lua"
)

// KeyReplay retains input identity without retaining conversation contents.
type KeyReplay struct {
	Target  string
	Session string
	Mode    string
}

// replayKeys queues one complete chord against the registry accepted by the host.
func (e *engine) replayKeys(L *lua.LState) int {
	keys, ok := L.Get(1).(lua.LString)
	if !ok {
		L.RaiseError("keymap.replay requires a key sequence string")
	}
	ctx := L.CheckTable(2)
	target, targetOK := ctx.RawGetString("target").(lua.LString)
	session, sessionOK := ctx.RawGetString("session").(*lua.LTable)
	input, inputOK := ctx.RawGetString("input").(*lua.LTable)
	if !targetOK || !sessionOK || !inputOK {
		L.RaiseError("keymap.replay requires the original callback context")
	}

	id, idOK := session.RawGetString("id").(lua.LString)
	mode, modeOK := input.RawGetString("mode").(lua.LString)
	if !idOK || len(id) == 0 || len(id) > 256 || strings.ContainsRune(string(id), 0) || !modeOK || mode == "*" {
		L.RaiseError("keymap.replay requires a valid session id and input mode")
	}
	if len(target) != 64 || string(target) != strings.ToLower(string(target)) {
		L.RaiseError("keymap.replay requires a valid input target")
	}
	if _, err := hex.DecodeString(string(target)); err != nil {
		L.RaiseError("keymap.replay requires a valid input target")
	}

	binding := keymap.Binding{Mode: string(mode), Keys: string(keys), Action: "validate"}
	if _, err := keymap.New([]keymap.Binding{binding}); err != nil {
		L.RaiseError("keymap.replay: %v", err)
	}

	e.emit(L, Effect{Name: "keymap.replay", Argument: string(keys), Data: KeyReplay{Target: string(target), Session: string(id), Mode: string(mode)}})
	return 0
}
