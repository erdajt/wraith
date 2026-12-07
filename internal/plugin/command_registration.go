package plugin

import (
	"fmt"

	lua "github.com/yuin/gopher-lua"
)

// registerCommand allocates a validated definition's callbacks before installing its owner layer.
// a completer gets a private id that never enters the public callback list.
func (e *engine) registerCommand(L *lua.LState, command Command, execute, complete *lua.LFunction) {
	if execute == nil {
		L.RaiseError("command callback must be a function")
	}
	needed := 1
	if complete != nil {
		needed++
	}
	if len(e.functions)+needed > 512 {
		e.pruneCallbacks()
	}
	if len(e.functions)+needed > 512 {
		L.RaiseError("plugin callback limit reached")
	}

	lease := e.surfaceLease()
	command.Callback = e.callback(L, execute)
	command.Complete = ""
	if complete != nil {
		e.serial++
		command.Complete = fmt.Sprintf("lua.complete.%d", e.serial)
		e.functions[command.Complete], e.callbackOwners[command.Complete] = complete, e.owner
	}
	command.Owner, command.Lease = e.owner, lease
	e.setOwnedCommand(command)
}
