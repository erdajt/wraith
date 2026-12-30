package plugin

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	lua "github.com/yuin/gopher-lua"
)

type packageRecord struct {
	module       *lua.LTable
	owner        string
	loading      bool
	dependencies []string
}

// clonePackages detaches dependency lists before a registration transaction.
func (e *engine) clonePackages() map[string]packageRecord {
	records := maps.Clone(e.packages)
	for name, record := range records {
		record.dependencies = slices.Clone(record.dependencies)
		records[name] = record
	}
	return records
}

// unloadPlugin restores covered registrations and defers resource disposal until host acceptance.
func (e *engine) unloadPlugin(name string) error {
	record, ok := e.packages[name]
	if !ok {
		return fmt.Errorf("plugin is not loaded: %s", name)
	}
	if record.loading || record.owner == e.owner || slices.Contains(e.packageCalls, record.owner) {
		return fmt.Errorf("cannot unload the currently executing plugin: %s", name)
	}
	for _, dependent := range slices.Sorted(maps.Keys(e.packages)) {
		candidate := e.packages[dependent]
		if slices.Contains(candidate.dependencies, record.owner) {
			return fmt.Errorf("plugin %s is required by %s", name, dependent)
		}
	}
	for id, call := range e.scheduled {
		if call.owner != record.owner {
			continue
		}
		if call.deferred.phase == deferredNone {
			delete(e.scheduled, id)
		} else if call.deferred.phase != deferredCleanup {
			call.deferred.phase = deferredCanceling
			call.deferred.reason = "released"
			e.scheduled[id] = call
		}
	}
	for id, callback := range e.resources {
		if callback.owner == record.owner {
			e.released = append(e.released, id)
			delete(e.resources, id)
			delete(e.delivered, id)
		}
	}
	e.manifest.Resources = slices.DeleteFunc(e.manifest.Resources, func(id string) bool { return slices.Contains(e.released, id) })
	e.effects = slices.DeleteFunc(e.effects, func(effect Effect) bool {
		return effect.Name == "resource.activate" && slices.Contains(e.released, effect.Argument)
	})
	if _, ok := e.surfaceOwners[record.owner]; ok {
		e.surfaceReleased = append(e.surfaceReleased, record.owner)
		delete(e.surfaceOwners, record.owner)
	}
	if e.surfacePreview != nil {
		e.surfacePreview.RevokeOwner(record.owner)
	}
	e.effects = slices.DeleteFunc(e.effects, func(effect Effect) bool {
		if mutation, ok := effect.Data.(SurfaceMutation); ok && mutation.TargetOwner == record.owner {
			return true
		}
		return effect.Owner == record.owner && (effect.Name == "surface.apply" || effect.Name == "dialog.open")
	})
	e.manifest.Surface = slices.DeleteFunc(e.manifest.Surface, func(mutation SurfaceMutation) bool {
		return mutation.Owner == record.owner || mutation.TargetOwner == record.owner
	})
	if encoded, err := json.Marshal(e.manifest.Surface); err == nil {
		e.surfaceStartupBytes = len(encoded)
	}
	e.manifest.Hooks = slices.DeleteFunc(e.manifest.Hooks, func(hook HookDefinition) bool { return hook.Owner == record.owner })
	for _, all := range []*[]AskedDefinition{&e.manifest.Gates, &e.manifest.Requests} {
		*all = slices.DeleteFunc(*all, func(definition AskedDefinition) bool { return definition.Owner == record.owner })
	}
	e.manifest.Settings = slices.DeleteFunc(e.manifest.Settings, func(s Setting) bool { return s.Owner == record.owner })
	e.manifest.Instructions = slices.DeleteFunc(e.manifest.Instructions, func(i Instruction) bool { return i.Owner == record.owner })
	if p := e.manifest.Standins; p != nil && p.Owner == record.owner {
		e.manifest.Standins = nil
	}
	e.removeOwnerExtensions(record.owner)
	e.moduleProviders = slices.DeleteFunc(e.moduleProviders, func(provider moduleProvider) bool { return provider.owner == record.owner })
	e.removeOwnerRegistrations(record.owner)
	for key, layers := range e.commandLayers {
		e.commandLayers[key] = slices.DeleteFunc(layers, func(layer ownedCommand) bool {
			return e.callbackOwners[layer.command.Callback] == record.owner
		})
		e.refreshOwnedCommand(key)
	}
	e.effects = slices.DeleteFunc(e.effects, func(effect Effect) bool {
		call, pending := e.scheduled[effect.Argument]
		return e.callbackOwners[effect.Name] == record.owner ||
			(effect.Name == "schedule.callback" && (!pending || call.deferred.phase == deferredCanceling))
	})
	e.cleanup = slices.DeleteFunc(e.cleanup, func(hook cleanupHook) bool {
		if hook.owner != record.owner {
			return false
		}
		e.disposing = append(e.disposing, hook)
		return true
	})
	delete(e.loaded, name)
	delete(e.packages, name)
	if e.required != nil && e.required.owner == record.owner {
		e.required = nil
	}
	e.dirty = !e.setup
	e.refreshManifest()
	return nil
}
