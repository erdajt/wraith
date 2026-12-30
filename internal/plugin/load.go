package plugin

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/erdajt/wraith/internal/config"
	"github.com/erdajt/wraith/internal/variables"
	lua "github.com/yuin/gopher-lua"
	"golang.org/x/sys/unix"
)

type runtimeHosts struct {
	services    *resourceManager
	surfaces    *SurfaceStore
	invocations *invocationManager
	paths       config.Paths
	packages    []PackageRoot
	defaults    []string
	required    []Requirement
	official    []OfficialPackage
	diagnostics []string
	reserved    []string
	bare        bool
	hidden      *variables.Hidden
}

// load initializes trusted user code without sourcing project files or environment module paths.
func load(parent context.Context, directory string, c config.Config, actions []string, hosts ...runtimeHosts) (out *engine, err error) {
	directory, err = filepath.Abs(directory)
	if err != nil {
		return nil, err
	}
	L := lua.NewState(lua.Options{SkipOpenLibs: true})
	e := &engine{L: L, manifest: Manifest{Config: c}, functions: map[string]*lua.LFunction{}, events: map[string][]string{}, actions: map[string]bool{}, builtins: map[string]bool{}, setup: true}
	if len(hosts) > 0 {
		e.services, e.surfaces, e.invocations, e.hidden = hosts[0].services, hosts[0].surfaces, hosts[0].invocations, hosts[0].hidden
		e.reserved = hosts[0].reserved
	} else {
		e.services = newResourceManager(parent)
		e.surfaces = newSurfaceStore(e.services.prefix)
		e.invocations = newInvocationManager(e.services.prefix, e.services.discard)
		e.hidden = &variables.Hidden{}
	}
	e.surfaceOwners = map[string]string{"config": e.surfaces.OwnerLease("config"), "core": e.surfaces.OwnerLease("core")}
	e.initOwnership()
	for _, name := range actions {
		e.actions[name] = true
		e.builtins[name] = true
	}
	e.rebuildCommandCatalog()
	ok := false
	defer func() {
		if !ok {
			e.invocations.close()
			e.services.close()
			e.surfaces.close()
			err = errors.Join(err, e.teardown(0))
			L.Close()
		}
	}()
	ctx, cancel := context.WithTimeout(parent, 2*time.Second)
	defer cancel()
	L.SetContext(ctx)
	for _, open := range []lua.LGFunction{lua.OpenPackage, lua.OpenBase, lua.OpenTable, lua.OpenString, lua.OpenMath, lua.OpenCoroutine, lua.OpenIo, lua.OpenOs, lua.OpenDebug} {
		L.Push(L.NewFunction(open))
		L.Call(0, 0)
	}
	e.nativeModules, err = captureNativeModules(L)
	if err != nil {
		return nil, err
	}
	if err := e.installLoader(directory); err != nil {
		return nil, err
	}
	api := L.NewTable()
	api.RawSetString("api_version", lua.LNumber(2))
	L.SetGlobal("wraith", api)
	e.installConfig(api)
	e.installJSON(api)
	e.installText(api)
	e.installShell(api)
	e.installFilesystem(api)
	e.installTimers(api)
	e.installHTTP(api)
	e.installRegistration(api)
	e.installEventTargets(api)
	e.installEventMatcher(api)
	e.installAsyncEventMatcher(api)
	e.installReadyReplay(api)
	e.installHooks(api)
	e.installGates(api)
	e.installSettings(api)
	e.installInstructions(api)
	e.installStandins(api)
	e.installExtensions(api)
	e.installMeanwhile(api.RawGetString("tools").(*lua.LTable))
	e.installInvocations(api)
	e.installImages(api)
	e.installWorkspace(api)
	e.installWorkspaceQueries(api)
	e.installConversations(api)
	e.installTerminals(api)
	e.installBlocks(api)
	e.installPlugins(api)
	e.installSchedule(api)
	e.installStatus(api)
	e.installDialogs(api)
	e.installBuffers(api)
	e.installBufferMappings(api)
	e.installWindows(api)
	e.installRegions(api)
	e.installResources(api)
	e.installProcess(api)
	e.installCoroutines()
	e.installDiagnostics(api)
	var paths config.Paths
	if len(hosts) > 0 {
		paths = hosts[0].paths
	}
	if err := e.installPaths(api, directory, paths); err != nil {
		return nil, err
	}

	if len(hosts) > 0 {
		if err := e.installPackageModules(hosts[0].packages); err != nil {
			return nil, err
		}
		e.official, e.release = hosts[0].official, hosts[0].required
		e.manifest.Diagnostics = append(e.manifest.Diagnostics, hosts[0].diagnostics...)
	}

	e.installModuleDiscovery(api)
	e.installModuleProviders(api)
	e.guardHookAPIs(api)
	var fn *lua.LFunction
	if len(hosts) == 0 || !hosts[0].bare {
		fn, err = loadFile(L, filepath.Join(directory, "init.lua"))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	if fn != nil {
		if err := L.CallByParam(lua.P{Fn: fn, NRet: 1, Protect: true}); err != nil {
			return nil, fmt.Errorf("%s%w", e.slow(), err)
		}
		if cleanup, ok := L.Get(-1).(*lua.LFunction); ok {
			e.addCleanup(cleanup)
		}
		L.Pop(1)
	}
	if len(hosts) > 0 {
		if failure := e.setupDefaults(hosts[0].defaults); len(hosts[0].defaults) > 0 {
			e.undeclared = cmp.Or(failure, "the package manager was not set up")
		}
		e.judgeReady()
	}
	if err := e.validateRegistry(); err != nil {
		return nil, err
	}
	e.subscriptions()
	e.services.discard(e.released)
	e.released = nil
	for _, owner := range e.surfaceReleased {
		e.surfaces.RevokeOwner(owner)
	}
	e.surfaceReleased = nil
	hooks := e.disposing
	e.disposing = nil
	if err := e.disposeRegistry(registryDisposal{hooks: hooks, modules: e.retiredModuleExecutions()}); err != nil {
		return nil, err
	}
	e.acceptExtensions()
	e.setup, ok = false, true
	return e, nil
}

// setupDefaults activates official modules the user's init.lua left alone; a failure is reported, not fatal, and the
// first is returned.
func (e *engine) setupDefaults(modules []string) (failure string) {
	L := e.L
	loaded, _ := L.GetField(L.GetGlobal("package"), "loaded").(*lua.LTable)
	for _, name := range modules {
		if loaded == nil || loaded.RawGetString(name) != lua.LNil {
			continue
		}
		err := L.CallByParam(lua.P{Fn: L.GetGlobal("require"), NRet: 1, Protect: true}, lua.LString(name))
		if err == nil {
			module, _ := L.Get(-1).(*lua.LTable)
			L.Pop(1)
			if module != nil {
				if setup, ok := module.RawGetString("setup").(*lua.LFunction); ok {
					err = L.CallByParam(lua.P{Fn: setup, Protect: true})
				}
			}
		}
		if err == nil {
			continue
		}
		reason, _, _ := strings.Cut(e.slow()+err.Error(), "\n")
		if failure == "" {
			failure = name + ": " + reason
		}
		if len(e.manifest.Diagnostics) < 64 {
			e.manifest.Diagnostics = append(e.manifest.Diagnostics, name+": "+reason)
		}
	}
	return failure
}

// slow names the package that used up the time there was, to stand in front of the error it ended in.
func (e *engine) slow() string {
	if e.late == "" {
		return ""
	}
	return e.late + " took too long to load: "
}

// loadFile bounds source reads before compiling a text-only chunk with its path in errors.
func loadFile(L *lua.LState, path string) (*lua.LFunction, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, fmt.Errorf("lua source must be a regular file: %s", path)
	}
	data, err := io.ReadAll(io.LimitReader(f, (1<<20)+1))
	if err != nil || len(data) > 1<<20 {
		return nil, fmt.Errorf("cannot read lua source within 1 mib: %s", path)
	}
	return L.Load(bytes.NewReader(data), "@"+path)
}
