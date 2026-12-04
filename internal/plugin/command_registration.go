package plugin

import (
	"slices"

	lua "github.com/yuin/gopher-lua"
)

// registerCommand allocates a validated definition's callbacks before installing its owner layer.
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
		command.Complete = e.callback(L, complete)
		e.manifest.Callbacks = slices.DeleteFunc(e.manifest.Callbacks, func(id string) bool { return id == command.Complete })
	}
	command.Owner, command.Lease = e.owner, lease
	e.setOwnedCommand(command)
}
