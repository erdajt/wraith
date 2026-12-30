package plugin

import (
	"encoding/json"

	lua "github.com/yuin/gopher-lua"
)

// installInvocations stages replies and continuations without making Lua wait for managed callbacks.
// a completion settles once, with items checked against its frozen query.
func (e *engine) installInvocations(api *lua.LTable) {
	L := e.L
	table := L.NewTable()
	for _, kind := range []string{"emit", "finish", "fail"} {
		table.RawSetString(kind, L.NewFunction(func(L *lua.LState) int {
			id := L.CheckString(1)
			if id != e.invocationID || !e.invocations.valid(id) {
				L.RaiseError("invocation is canceled or does not belong to this callback")
			}
			if e.completion != nil {
				if kind == "emit" {
					L.RaiseError("command completion cannot emit streaming replies")
				}
				for _, staged := range e.effects {
					if reply, ok := staged.Data.(InvocationEffect); staged.Name == "invocation.reply" && ok && reply.ID == id {
						L.RaiseError("command completion already has a terminal reply")
					}
				}
			}
			effect := InvocationEffect{ID: id, Kind: kind}
			if kind == "fail" {
				effect.Error = L.CheckString(2)
				if effect.Error == "" || len(effect.Error) > 4096 {
					L.RaiseError("invocation failure requires a message within 4096 bytes")
				}
			} else if e.completion != nil {
				data, err := completionItems(*e.completion, L.Get(2))
				if err != nil {
					L.RaiseError("invocation.finish: %v", err)
				}
				effect.Data = data
			} else {
				value, err := e.jsonCodec.toGo(L.Get(2), 0, &jsonBudget{active: map[*lua.LTable]bool{}})
				if err != nil {
					L.RaiseError("invocation.%s: %v", kind, err)
				}
				data, err := json.Marshal(value)
				if err != nil {
					L.RaiseError("invocation.%s: %v", kind, err)
				}
				effect.Data, err = invocationPayload(data)
				if err != nil {
					L.RaiseError("invocation.%s: %v", kind, err)
				}
			}
			e.emit(L, Effect{Name: "invocation.reply", Argument: id, Data: effect})
			return 0
		}))
	}
	table.RawSetString("cancelled", L.NewFunction(func(L *lua.LState) int {
		L.Push(lua.LBool(!e.invocations.valid(L.CheckString(1))))
		return 1
	}))
	table.RawSetString("defer", L.NewFunction(func(L *lua.LState) int {
		id, named := L.Get(1).(lua.LString)
		function, callable := L.Get(2).(*lua.LFunction)
		if L.GetTop() < 2 || L.GetTop() > 3 || !named || !callable {
			L.RaiseError("invocation.defer requires an id string, a callback and optional cleanup options")
		}
		var cleanup *lua.LFunction
		if value := L.Get(3); value != lua.LNil {
			options, ok := value.(*lua.LTable)
			if !ok || options.Metatable != lua.LNil {
				L.RaiseError("invocation.defer options require a plain table")
			}
			options.ForEach(func(key, value lua.LValue) {
				name, named := key.(lua.LString)
				callback, callable := value.(*lua.LFunction)
				if !named || name != "cleanup" || !callable {
					L.RaiseError("invocation.defer options require a cleanup function")
				}
				cleanup = callback
			})
		}

		handle, err := e.stageDeferred(string(id), function, cleanup)
		if err != nil {
			L.RaiseError("invocation.defer: %v", err)
		}
		L.Push(lua.LString(handle))
		return 1
	}))
	for name, transition := range map[string]func(string) (bool, error){
		"resume": e.resumeDeferred, "cancel_deferred": e.cancelDeferred,
	} {
		table.RawSetString(name, L.NewFunction(func(L *lua.LState) int {
			handle, ok := L.Get(1).(lua.LString)
			if L.GetTop() != 1 || !ok {
				L.RaiseError("invocation.%s requires one handle string", name)
			}
			changed, err := transition(string(handle))
			if err != nil {
				L.RaiseError("invocation.%s: %v", name, err)
			}
			L.Push(lua.LBool(changed))
			return 1
		}))
	}
	api.RawSetString("invocation", table)
}

// invocationContext preserves explicit JSON containers while adding immutable call identity.
func (e *engine) invocationContext(value lua.LValue, start *InvocationStart) (lua.LValue, error) {
	if e.invocationID == "" {
		return value, nil
	}
	table, ok := value.(*lua.LTable)
	if !ok {
		table = e.L.NewTable()
	}
	metadata := e.L.NewTable()
	metadata.RawSetString("id", lua.LString(e.invocationID))
	if start != nil {
		metadata.RawSetString("kind", lua.LString(start.Binding.Kind))
		metadata.RawSetString("name", lua.LString(start.Binding.Name))
		metadata.RawSetString("method", lua.LString(start.Binding.Method))
		var decoded any
		if err := json.Unmarshal(start.Data, &decoded); err != nil {
			return nil, err
		}
		data, err := e.jsonCodec.toLua(decoded, 0, &jsonBudget{})
		if err != nil {
			return nil, err
		}
		table.RawSetString("data", data)
	}
	table.RawSetString("invocation", metadata)
	return table, nil
}

// acceptExtensions keeps accepted callbacks alive while a replacement awaits host publication.
func (e *engine) acceptExtensions() {
	e.acceptedExtensions = map[string]bool{}
	for _, definition := range e.manifest.Providers {
		e.acceptedExtensions[definition.Models], e.acceptedExtensions[definition.Show], e.acceptedExtensions[definition.Chat] = true, true, true
	}
	for _, definition := range e.manifest.Tools {
		e.acceptedExtensions[definition.Callback] = true
		if definition.Prepare != "" {
			e.acceptedExtensions[definition.Prepare] = true
		}
	}
	for _, asked := range e.manifest.asked() {
		e.acceptedExtensions[asked.Callback] = true
	}
	if p := e.manifest.Standins; p != nil {
		e.acceptedExtensions[p.Callback] = true
	}
	for _, command := range e.manifest.Commands {
		if command.Complete != "" {
			e.acceptedExtensions[command.Complete] = true
		}
	}
}
