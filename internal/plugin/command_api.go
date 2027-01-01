package plugin

import (
	"errors"
	"slices"
	"strings"

	lua "github.com/yuin/gopher-lua"
)

// commandDefinition resolves an exact visible name without allocating ownership state.
func (e *engine) commandDefinition(name string) (CommandBinding, *Command) {
	entry, found := e.manifest.LookupCommand(name)
	if !found {
		return CommandBinding{}, nil
	}
	if entry.Binding.Kind == "native" {
		return entry.Binding, nil
	}
	for _, command := range e.manifest.Commands {
		if command.Name == entry.Binding.Name {
			return entry.Binding, &command
		}
	}
	return CommandBinding{}, nil
}

// getCommand returns detached metadata for one exact staged definition.
func (e *engine) getCommand(L *lua.LState) int {
	name, ok := L.Get(1).(lua.LString)
	if L.GetTop() != 1 || !ok || len(name) > 80 || !commandAlias.MatchString(string(name)) && name != "?" {
		L.RaiseError("commands.get requires one exact command name")
	}
	binding, command := e.commandDefinition(string(name))
	if binding.Kind == "" {
		L.Push(lua.LNil)
		return 1
	}
	metadata := L.NewTable()
	metadata.RawSetString("name", lua.LString(binding.Name))
	metadata.RawSetString("kind", lua.LString(binding.Kind))
	metadata.RawSetString("bang", lua.LFalse)
	metadata.RawSetString("definition", lua.LString("native:"+binding.Name))
	if command != nil {
		metadata.RawSetString("definition", lua.LString(command.Callback))
		metadata.RawSetString("description", lua.LString(command.Description))
		metadata.RawSetString("arguments", lua.LBool(command.NeedsArgument))
		metadata.RawSetString("bang", lua.LBool(command.Bang))
		metadata.RawSetString("private", lua.LBool(command.Private))
		metadata.RawSetString("scope", lua.LString("shown"))
		if command.Own {
			metadata.RawSetString("scope", lua.LString("own"))
		}
		metadata.RawSetString("owner", lua.LString(command.Owner))
		metadata.RawSetString("lease", lua.LString(command.Lease))
		aliases, visibleAliases := L.NewTable(), L.NewTable()
		metadata.RawSetString("aliases", aliases)
		metadata.RawSetString("visible_aliases", visibleAliases)
		for _, alias := range command.Aliases {
			aliases.Append(lua.LString(alias))
			expected := command.Binding()
			expected.LookupName = alias
			if entry, found := e.manifest.LookupCommand(alias); found && entry.Binding == expected {
				visibleAliases.Append(lua.LString(alias))
			}
		}
	}
	L.Push(metadata)
	return 1
}

// runCommand queues an exact definition with current callback input ownership.
func (e *engine) runCommand(L *lua.LState) int {
	name, ok := L.Get(1).(lua.LString)
	if L.GetTop() < 1 || L.GetTop() > 2 || !ok || len(name) > 80 || !commandAlias.MatchString(string(name)) && name != "?" {
		L.RaiseError("commands.run requires an exact name and optional options")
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
	if L.GetTop() != 2 || !named || !contextual || len(name) > 80 || !commandName.MatchString(string(name)) && name != "?" {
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
	direct, _ := metadata.RawGetString("direct").(lua.LBool)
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
		Argument: string(argument), TypedName: string(typed), Bang: bool(bang), Direct: bool(direct),
		Origin: "replay", SourceOrigin: string(source),
		Input: &CommandInput{Target: string(target), Session: string(id), Mode: string(mode)},
	}
	canonicalBinding, _ := e.commandDefinition(string(name))
	if canonicalBinding.Kind == "" || canonicalBinding.Name != string(name) {
		L.RaiseError("commands.replay: unknown command")
	}
	lookup := string(typed)
	if bool(bang) && source != "action" {
		lookup = strings.TrimSuffix(lookup, "!")
	}
	call.Binding, _ = e.commandDefinition(lookup)
	canonicalBinding.LookupName = lookup
	if call.Binding != canonicalBinding {
		L.RaiseError("commands.replay: original command spelling is unavailable")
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
	if !call.matchesCommand(e.manifest) {
		return false
	}
	if call.Binding.Kind == "native" {
		return !call.Bang
	}
	return e.surfaceOwners[call.Binding.Owner] == call.Binding.Lease && e.surfaces.OwnerValid(call.Binding.Owner, call.Binding.Lease)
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
