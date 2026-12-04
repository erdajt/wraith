package plugin

import (
	"errors"
	"slices"

	lua "github.com/yuin/gopher-lua"
)

// commandDefinition resolves an exact visible name without allocating ownership state.
func (e *engine) commandDefinition(name string) (CommandBinding, *Command) {
	for _, command := range e.manifest.Commands {
		if command.Name == name {
			return command.Binding(), &command
		}
	}
	if e.builtins["command."+name] {
		return CommandBinding{Kind: "native", Name: name, LookupName: name}, nil
	}
	return CommandBinding{}, nil
}

// getCommand returns detached metadata for one exact staged definition.
func (e *engine) getCommand(L *lua.LState) int {
	name, ok := L.Get(1).(lua.LString)
	if L.GetTop() != 1 || !ok || !commandName.MatchString(string(name)) || len(name) > 80 {
		L.RaiseError("commands.get requires one canonical command name")
	}
	binding, command := e.commandDefinition(string(name))
	if binding.Kind == "" {
		L.Push(lua.LNil)
		return 1
	}
	metadata := L.NewTable()
	metadata.RawSetString("name", name)
	metadata.RawSetString("kind", lua.LString(binding.Kind))
	metadata.RawSetString("bang", lua.LFalse)
	metadata.RawSetString("definition", lua.LString("native:"+binding.Name))
	if command != nil {
		metadata.RawSetString("definition", lua.LString(command.Callback))
		metadata.RawSetString("description", lua.LString(command.Description))
		metadata.RawSetString("arguments", lua.LBool(command.NeedsArgument))
		metadata.RawSetString("bang", lua.LBool(command.Bang))
		metadata.RawSetString("owner", lua.LString(command.Owner))
		metadata.RawSetString("lease", lua.LString(command.Lease))
	}
	L.Push(metadata)
	return 1
}

// runCommand queues an exact definition with current callback input ownership.
func (e *engine) runCommand(L *lua.LState) int {
	name, ok := L.Get(1).(lua.LString)
	if L.GetTop() < 1 || L.GetTop() > 2 || !ok || !commandName.MatchString(string(name)) || len(name) > 80 {
		L.RaiseError("commands.run requires a canonical name and optional options")
	}
	call := CommandCall{TypedName: string(name), Origin: "action", SourceOrigin: "action"}
	if L.Get(2) != lua.LNil {
		options, ok := L.Get(2).(*lua.LTable)
		if !ok || options.Metatable != lua.LNil {
			L.RaiseError("commands.run options require a plain table")
		}
		options.ForEach(func(key, value lua.LValue) {
			field, named := key.(lua.LString)
			if !named {
				L.RaiseError("commands.run options require named fields")
			}
			switch field {
			case "argument":
				argument, ok := value.(lua.LString)
				if !ok {
					L.RaiseError("commands.run argument must be a string")
				}
				call.Argument = string(argument)
			case "bang":
				bang, ok := value.(lua.LBool)
				if !ok {
					L.RaiseError("commands.run bang must be a boolean")
				}
				call.Bang = bool(bang)
			default:
				L.RaiseError("commands.run options require argument or bang")
			}
		})
	}
	call.Binding, _ = e.commandDefinition(string(name))
	if call.Binding.Kind == "" {
		L.RaiseError("commands.run: unknown command")
	}
	if err := call.Validate(); err != nil {
		L.RaiseError("commands.run: %v", err)
	}
	if !e.commandDestinationValid(call) {
		L.RaiseError("commands.run destination is unavailable or does not support bang")
	}
	e.emit(L, Effect{Name: "command.execute", Data: call})
	return 0
}

// replayCommand preserves original command input while freezing the current definition.
func (e *engine) replayCommand(L *lua.LState) int {
	name, named := L.Get(1).(lua.LString)
	ctx, contextual := L.Get(2).(*lua.LTable)
	if L.GetTop() != 2 || !named || !contextual || !commandName.MatchString(string(name)) || len(name) > 80 {
		L.RaiseError("commands.replay requires a canonical name and original callback context")
	}
	metadata, commandOK := ctx.RawGetString("command").(*lua.LTable)
	argument, argumentOK := ctx.RawGetString("argument").(lua.LString)
	target, targetOK := ctx.RawGetString("target").(lua.LString)
	session, sessionOK := ctx.RawGetString("session").(*lua.LTable)
	input, inputOK := ctx.RawGetString("input").(*lua.LTable)
	if !commandOK || !argumentOK || !targetOK || !sessionOK || !inputOK || ctx.RawGetString("argument_truncated") != lua.LFalse {
		L.RaiseError("commands.replay requires complete untruncated command context")
	}
	canonical, canonicalOK := metadata.RawGetString("name").(lua.LString)
	typed, typedOK := metadata.RawGetString("typed_name").(lua.LString)
	bang, bangOK := metadata.RawGetString("bang").(lua.LBool)
	origin, originOK := metadata.RawGetString("origin").(lua.LString)
	source, sourceOK := metadata.RawGetString("source_origin").(lua.LString)
	id, idOK := session.RawGetString("id").(lua.LString)
	mode, modeOK := input.RawGetString("mode").(lua.LString)
	if !canonicalOK || canonical != name || !typedOK || !bangOK || !originOK || !sourceOK || !idOK || !modeOK {
		L.RaiseError("commands.replay requires matching typed command and input metadata")
	}
	if !slices.Contains([]string{"colon", "slash", "action", "replay"}, string(origin)) || origin != "replay" && origin != source {
		L.RaiseError("commands.replay requires a valid original command origin")
	}
	call := CommandCall{
		Argument: string(argument), TypedName: string(typed), Bang: bool(bang),
		Origin: "replay", SourceOrigin: string(source),
		Input: &CommandInput{Target: string(target), Session: string(id), Mode: string(mode)},
	}
	call.Binding, _ = e.commandDefinition(string(name))
	if call.Binding.Kind == "" {
		L.RaiseError("commands.replay: unknown command")
	}
	if err := call.Validate(); err != nil {
		L.RaiseError("commands.replay: %v", err)
	}
	if !e.commandDestinationValid(call) {
		L.RaiseError("commands.replay destination is unavailable or does not support bang")
	}
	e.emit(L, Effect{Name: "command.execute", Data: call})
	return 0
}

// commandDestinationValid rejects hidden, replaced or retired frozen destinations.
func (e *engine) commandDestinationValid(call CommandCall) bool {
	binding, command := e.commandDefinition(call.Binding.Name)
	if binding != call.Binding {
		return false
	}
	if command == nil {
		return binding.Kind == "native" && !call.Bang
	}
	return (!call.Bang || command.Bang) && e.surfaceOwners[binding.Owner] == binding.Lease && e.surfaces.OwnerValid(binding.Owner, binding.Lease)
}

// validateCommandEffects checks frozen destinations against the final staged registry.
func (e *engine) validateCommandEffects() error {
	for _, effect := range e.effects {
		if effect.Name != "command.execute" {
			continue
		}
		call, ok := effect.Data.(CommandCall)
		if !ok || call.Validate() != nil || !e.commandDestinationValid(call) {
			return errors.New("command destination changed before publication")
		}
	}
	return nil
}
