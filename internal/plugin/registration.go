package plugin

import (
	"regexp"
	"slices"

	"github.com/erdajt/wraith/internal/config"
	"github.com/erdajt/wraith/internal/keymap"
	lua "github.com/yuin/gopher-lua"
)

var customEventName = regexp.MustCompile(`^[a-z][a-z0-9_-]*(\.[a-z][a-z0-9_-]*)+$`)

var commandName = regexp.MustCompile(`^[a-z][a-z0-9-]*(\.[a-z0-9-]+)*!?$`)

// installRegistration exposes live bindings, commands and event subscriptions.
func (e *engine) installRegistration(api *lua.LTable) {
	L := e.L
	api.RawSetString("keymap", L.SetFuncs(L.NewTable(), map[string]lua.LGFunction{
		"replay": e.replayKeys,
		"parse": func(L *lua.LState) int {
			keys, err := keymap.Parse(L.CheckString(1))
			if err != nil {
				L.RaiseError("keymap.parse: %v", err)
			}
			result := L.NewTable()
			for _, key := range keys {
				result.Append(lua.LString(key))
			}
			L.Push(result)
			return 1
		},
		"validate": func(L *lua.LState) int {
			binding := keymap.Binding{Mode: L.CheckString(1), Keys: L.CheckString(2), Action: "validate"}
			if _, err := keymap.New([]keymap.Binding{binding}); err != nil {
				L.RaiseError("keymap.validate: %v", err)
			}
			L.Push(lua.LTrue)
			return 1
		},
		"set": func(L *lua.LState) int {
			e.registration(L)
			mode, keys := L.CheckString(1), L.CheckString(2)
			binding := keymap.Binding{Mode: mode, Keys: keys, Description: L.OptString(4, "lua mapping")}
			var callback *lua.LFunction
			switch target := L.Get(3).(type) {
			case lua.LString:
				binding.Action = string(target)
			case *lua.LTable:
				target.ForEach(func(key, value lua.LValue) {
					input, ok := value.(lua.LString)
					if key.String() != "keys" || !ok {
						L.RaiseError("native mapping requires {keys = string}")
					}
					binding.Input = string(input)
				})
			case *lua.LFunction:
				callback, binding.Action = target, "lua.callback.pending"
			default:
				L.RaiseError("keymap.set requires an action, native keys or callback")
			}
			var options struct {
				Default bool `json:"default"`
			}
			if given := L.OptTable(5, nil); given != nil {
				decodeTypedValue(L, given, &options)
			}
			if _, err := keymap.New([]keymap.Binding{binding}); err != nil {
				L.RaiseError("keymap.set: %v", err)
			}
			id, _ := bindingIdentity(binding)
			if len(e.bindingLayers[id]) == 0 && len(e.manifest.Config.Keymaps) >= 512 {
				L.RaiseError("keymap limit reached")
			}
			if callback != nil {
				binding.Action = e.callback(L, callback)
			}
			e.setOwnedBinding(id, binding, options.Default)
			if !slices.Contains(e.manifest.Overridden, "keymaps") {
				e.manifest.Overridden = append(e.manifest.Overridden, "keymaps")
			}
			return 0
		},
		"del": func(L *lua.LState) int {
			e.registration(L)
			mode, text := L.CheckString(1), L.CheckString(2)
			id, err := bindingIdentity(keymap.Binding{Mode: mode, Keys: text})
			if err != nil {
				L.RaiseError("keymap.del: %v", err)
			}
			if layers := e.bindingLayers[id]; len(layers) > 0 {
				layers = slices.DeleteFunc(layers, func(layer ownedBinding) bool { return layer.owner == e.owner })
				e.bindingLayers[id] = append(layers, ownedBinding{owner: e.owner, deleted: true})
				e.refreshOwnedBinding(id)
			}
			if !slices.Contains(e.manifest.Overridden, "keymaps") {
				e.manifest.Overridden = append(e.manifest.Overridden, "keymaps")
			}
			return 0
		},
		"release": func(L *lua.LState) int {
			e.registration(L)
			binding := keymap.Binding{Mode: L.CheckString(1), Keys: L.CheckString(2), Action: "validate"}
			if _, err := keymap.New([]keymap.Binding{binding}); err != nil {
				L.RaiseError("keymap.release: %v", err)
			}
			id, _ := bindingIdentity(binding)
			layers := e.bindingLayers[id]
			remaining := slices.DeleteFunc(layers, func(layer ownedBinding) bool { return layer.owner == e.owner })
			released := len(remaining) != len(layers)
			if released {
				e.bindingLayers[id] = remaining
				e.refreshOwnedBinding(id)
				if !slices.Contains(e.manifest.Overridden, "keymaps") {
					e.manifest.Overridden = append(e.manifest.Overridden, "keymaps")
				}
			}

			L.Push(lua.LBool(released))
			return 1
		},
	}))
	api.RawSetString("commands", L.SetFuncs(L.NewTable(), map[string]lua.LGFunction{
		"get":    e.getCommand,
		"run":    e.runCommand,
		"replay": e.replayCommand,
		"create": func(L *lua.LState) int {
			e.registration(L)
			name := L.CheckString(1)
			command := Command{Name: name}
			replace := false
			if options := L.OptTable(4, nil); options != nil {
				if options.Metatable != lua.LNil {
					L.RaiseError("command options require a plain table")
				}
				options.ForEach(func(key, value lua.LValue) {
					field, named := key.(lua.LString)
					if !named {
						L.RaiseError("command options require named fields")
					}
					if field == "aliases" {
						aliases, err := decodeCommandAliases(value)
						if err != nil {
							L.RaiseError("commands.create: %v", err)
						}
						command.Aliases = aliases
						return
					}

					if field == "complete" {
						choices, err := decodeCommandChoices(value)
						if err != nil {
							L.RaiseError("commands.create: %v", err)
						}
						command.Choices = choices
						return
					}

					if field == "arguments" && value == lua.LString("optional") {
						command.NeedsArgument, command.OptionalArgument = true, true
						return
					}

					if field == "scope" {
						if value != lua.LString("own") && value != lua.LString("shown") {
							L.RaiseError("the scope of a command is own or shown")
						}
						command.Own = value == lua.LString("own")
						return
					}

					if field == "leader" {
						keys, text := value.(lua.LString)
						if err := config.ValidSequence(string(keys)); !text || err != nil {
							L.RaiseError("the leader of a command is single characters with spaces between them, such as \"b\" or \"c n\"")
						}
						command.Leader = string(keys)
						return
					}

					if field == "prompt" {
						pattern, text := value.(lua.LString)
						if !text || pattern == "" || len(pattern) > 256 {
							L.RaiseError("the prompt of a command is a regular expression of at most 256 bytes")
						}
						if _, err := regexp.Compile(string(pattern)); err != nil {
							L.RaiseError("the prompt of a command: %v", err)
						}
						command.Prompt = string(pattern)
						return
					}

					flag, boolean := value.(lua.LBool)
					if !boolean {
						L.RaiseError("replace, arguments, bang, private and direct require boolean values")
					}
					switch field {
					case "replace":
						replace = bool(flag)
					case "arguments":
						command.NeedsArgument = bool(flag)
					case "bang":
						command.Bang = bool(flag)
					case "private":
						command.Private = bool(flag)
					case "direct":
						command.Direct = bool(flag)
					default:
						L.RaiseError("command options require replace, arguments, bang, scope, private, direct, leader, prompt, aliases or complete")
					}
				})
			}
			if err := e.validateCommandRegistration(command, replace); err != nil {
				L.RaiseError("commands.create: %v", err)
			}

			command.Description = L.OptString(3, "lua command")
			function := L.CheckFunction(2)
			e.registerCommand(L, command, function, nil)
			return 0
		},
		"delete": func(L *lua.LState) int {
			e.registration(L)
			name := L.CheckString(1)
			if err := e.validateCanonicalCommand(name); err != nil {
				L.RaiseError("commands.delete: %v", err)
			}
			if layers := e.commandLayers[name]; len(layers) > 0 {
				layers = slices.DeleteFunc(layers, func(layer ownedCommand) bool { return layer.owner == e.owner })
				e.commandLayers[name] = append(layers, ownedCommand{owner: e.owner, deleted: true})
				e.refreshOwnedCommand(name)
			}
			return 0
		},
		"release": func(L *lua.LState) int {
			e.registration(L)
			name := L.CheckString(1)
			if err := e.validateCanonicalCommand(name); err != nil {
				L.RaiseError("commands.release: %v", err)
			}
			layers := e.commandLayers[name]
			remaining := slices.DeleteFunc(layers, func(layer ownedCommand) bool { return layer.owner == e.owner })
			released := len(remaining) != len(layers)
			if released {
				e.commandLayers[name] = remaining
				e.refreshOwnedCommand(name)
			}

			L.Push(lua.LBool(released))
			return 1
		},
	}))
	api.RawSetString("events", L.SetFuncs(L.NewTable(), map[string]lua.LGFunction{
		"on": func(L *lua.LState) int {
			e.registration(L)
			name := L.CheckString(1)
			if !validEventName(name) {
				L.RaiseError("unknown event: %s", name)
			}
			if len(e.events[name]) >= 32 {
				L.RaiseError("events.on: event listener limit reached")
			}
			id := e.callback(L, L.Get(2))
			e.events[name] = append(e.events[name], id)
			L.Push(lua.LString(id))
			return 1
		},
		"emit": func(L *lua.LState) int {
			name := L.CheckString(1)
			if !customEventName.MatchString(name) || len(name) > 128 {
				L.RaiseError("events.emit requires a namespaced event")
			}
			var match *string
			if options := L.OptTable(3, nil); options != nil {
				options.ForEach(func(key, _ lua.LValue) {
					field, ok := key.(lua.LString)
					if !ok || field != "match" {
						L.RaiseError("events.emit: unknown option %s", key)
					}
				})
				match = eventMatch(L, options.RawGetString("match"))
			}

			value, err := decodeValue(L.Get(2))
			if err != nil {
				L.RaiseError("events.emit: %v", err)
			}
			e.emit(L, Effect{Name: "event.emit", Argument: name, Data: value, Match: match})
			return 0
		},
		"off": func(L *lua.LState) int {
			if !e.setup && !e.closing {
				e.dirty = true
			}
			id := L.CheckString(1)
			for name, ids := range e.events {
				e.events[name] = slices.DeleteFunc(ids, func(value string) bool { return value == id })
			}
			return 0
		},
	}))
}

// registration stages structural changes for host validation before publication.
func (e *engine) registration(L *lua.LState) {
	if e.closing {
		L.RaiseError("registrations are disabled during teardown")
	}
	e.dirty = !e.setup
}
