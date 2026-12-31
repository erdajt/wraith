package plugin

import (
	"errors"
	"fmt"
	"maps"
	"slices"

	lua "github.com/yuin/gopher-lua"
)

// installPlugins loads setup modules with independent registration and cleanup transactions.
func (e *engine) installPlugins(api *lua.LTable) {
	L := e.L
	e.loaded = map[string]bool{}
	e.packages = map[string]packageRecord{}
	plugins := L.SetFuncs(L.NewTable(), map[string]lua.LGFunction{
		"identity": func(L *lua.LState) int {
			if L.GetTop() != 1 {
				L.RaiseError("plugins.identity requires one string name")
			}
			name, ok := L.Get(1).(lua.LString)
			if !ok {
				L.RaiseError("plugins.identity requires one string name")
			}

			if record, exists := e.packages[string(name)]; exists && !record.loading && record.module != nil {
				L.Push(lua.LString(record.owner))
			} else {
				L.Push(lua.LNil)
			}
			return 1
		},
		"state": func(L *lua.LState) int {
			name, ok := L.Get(1).(lua.LString)
			if !ok {
				L.RaiseError("plugins.state requires a string name")
			}
			if record, exists := e.packages[string(name)]; exists {
				state := "loaded"
				if record.loading {
					state = "loading"
				}
				L.Push(lua.LString(state))
			} else {
				L.Push(lua.LNil)
			}
			return 1
		},
		"official": func(L *lua.LState) int {
			packages := L.NewTable()
			for _, shipped := range e.official {
				record := L.NewTable()
				record.RawSetString("name", lua.LString(shipped.Name))
				record.RawSetString("source", lua.LString(shipped.Source))
				record.RawSetString("directory", lua.LString(shipped.Directory))
				record.RawSetString("module", lua.LString(shipped.Module))
				record.RawSetString("required", lua.LBool(shipped.Required))
				if shipped.Priority != 0 {
					record.RawSetString("priority", lua.LNumber(shipped.Priority))
				}
				packages.Append(record)
			}
			L.Push(packages)
			return 1
		},
		"list": func(L *lua.LState) int {
			names := L.NewTable()
			for _, name := range slices.Sorted(maps.Keys(e.loaded)) {
				names.Append(lua.LString(name))
			}
			L.Push(names)
			return 1
		},
		"unload_many": func(L *lua.LState) int {
			if e.closing {
				L.RaiseError("plugin unload is disabled during teardown")
			}
			list := L.CheckTable(1)
			if list.Len() > 128 {
				L.RaiseError("plugins.unload_many accepts at most 128 names")
			}
			names, count := make([]string, list.Len()), 0
			list.ForEach(func(key, value lua.LValue) {
				index, numeric := key.(lua.LNumber)
				name, text := value.(lua.LString)
				if !numeric || index < 1 || index > lua.LNumber(len(names)) || index != lua.LNumber(int(index)) || !text {
					L.RaiseError("plugins.unload_many requires a consecutive string array")
				}
				names[int(index)-1] = string(name)
				count++
			})
			if count != len(names) {
				L.RaiseError("plugins.unload_many requires a consecutive string array")
			}
			if err := e.unloadPlugins(names); err != nil {
				L.RaiseError("plugins.unload_many: %v", err)
			}
			return 0
		},
		"unload": func(L *lua.LState) int {
			e.registration(L)
			if err := e.unloadPlugin(L.CheckString(1)); err != nil {
				L.RaiseError("%v", err)
			}
			return 0
		},
		"call": func(L *lua.LState) int {
			if e.closing {
				L.RaiseError("package calls are disabled during teardown")
			}
			if L.GetTop() > 18 {
				L.RaiseError("plugins.call accepts at most 16 arguments")
			}
			args := make([]lua.LValue, max(0, L.GetTop()-2))
			for i := range args {
				args[i] = L.Get(i + 3)
			}
			value, err := e.callPackage(L, L.CheckString(1), L.CheckString(2), args)
			if err != nil {
				L.RaiseError("plugins.call: %v", err)
			}
			L.Push(value)
			return 1
		},
		"depend": func(L *lua.LState) int {
			e.registration(L)
			if err := e.dependOnPackage(e.owner, L.CheckString(1)); err != nil {
				L.RaiseError("plugins.depend: %v", err)
			}
			return 0
		},
		"load": func(L *lua.LState) int {
			e.registration(L)
			name := L.CheckString(1)
			if e.loaded[name] || len(e.loaded) >= 128 {
				L.RaiseError("plugin already loaded or plugin limit reached: %s", name)
			}
			dependency, known := true, name
			if options := L.OptTable(3, nil); options != nil {
				options.ForEach(func(key, value lua.LValue) {
					flag, isFlag := value.(lua.LBool)
					text, isText := value.(lua.LString)
					switch {
					case key.String() == "dependency" && isFlag:
						dependency = bool(flag)
					case key.String() == "name" && isText && extensionName.MatchString(string(text)):
						known = string(text)
					default:
						L.RaiseError("plugin load options are a boolean dependency and a name of lowercase letters, digits, - and _")
					}
				})
			}
			if err := e.loadPlugin(L, name, L.OptTable(2, L.NewTable()), dependency, known); err != nil {
				L.RaiseError("plugin %s: %v", name, err)
			}
			return 0
		},
	})
	e.installRequired(plugins)
	api.RawSetString("plugins", plugins)
}

// loadPlugin restores partial registrations and releases new resources even when Lua catches failure. known is the name
// the package has for the user, which no other may have.
func (e *engine) loadPlugin(L *lua.LState, name string, options *lua.LTable, dependency bool, known string) (err error) {
	for module, record := range e.packages {
		if record.name == known {
			return fmt.Errorf("%s is already called %s: give one of them another name with name = \"...\"", module, known)
		}
	}
	previous := e.L
	e.L = L
	defer func() { e.L = previous }()

	before := e.captureRegistry()
	parentOwner := e.owner
	e.serial++
	owner := fmt.Sprintf("plugin:%s:%d", known, e.serial)
	e.owner = owner
	e.loaded[name] = true
	e.packages[name] = packageRecord{name: known, owner: owner, loading: true}
	defer func() { e.owner = parentOwner }()
	defer func() {
		if err != nil {
			if e.late == "" && L.Context().Err() != nil {
				e.late = name
			}
			disposal := e.restoreRegistry(before)
			err = errors.Join(err, e.disposeRegistry(disposal))
		}
	}()
	if err := L.CallByParam(lua.P{Fn: L.GetGlobal("require"), NRet: 1, Protect: true}, lua.LString(name)); err != nil {
		return err
	}
	module, ok := L.Get(-1).(*lua.LTable)
	L.Pop(1)
	if !ok {
		return errors.New("module must return a table with setup")
	}
	record := e.packages[name]
	record.module = module
	e.packages[name] = record
	setup, ok := module.RawGetString("setup").(*lua.LFunction)
	if !ok {
		return errors.New("module has no setup function")
	}
	if value := module.RawGetString("teardown"); value != lua.LNil {
		teardown, ok := value.(*lua.LFunction)
		if !ok {
			return errors.New("module teardown must be a function")
		}
		e.addCleanup(teardown)
	}
	if err := L.CallByParam(lua.P{Fn: setup, NRet: 1, Protect: true}, options); err != nil {
		return fmt.Errorf("setup: %w", err)
	}
	if cleanup, ok := L.Get(-1).(*lua.LFunction); ok {
		e.addCleanup(cleanup)
	}
	L.Pop(1)
	record = e.packages[name]
	record.loading = false
	e.packages[name] = record
	if dependency {
		for _, parent := range e.packages {
			if parent.owner == parentOwner {
				if err := e.dependOnPackage(parentOwner, name); err != nil {
					return err
				}
				break
			}
		}
	}
	e.dirty = !e.setup
	return e.validateDeferredEffects()
}
