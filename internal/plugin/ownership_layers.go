package plugin

import (
	"maps"
	"slices"
	"strings"

	"github.com/erdajt/wraith/internal/keymap"
)

type ownedCommand struct {
	owner   string
	command Command
	order   uint64
	deleted bool
}

type ownedBinding struct {
	owner   string
	binding keymap.Binding
	deleted bool
	yields  bool
}

type ownershipLayers struct {
	owner          string
	callbackOwners map[string]string
	commandLayers  map[string][]ownedCommand
	bindingLayers  map[string][]ownedBinding
}

// initOwnership records configuration bindings beneath later package overrides.
func (e *engine) initOwnership() {
	e.ownershipLayers = ownershipLayers{
		owner: "config", callbackOwners: map[string]string{},
		commandLayers: map[string][]ownedCommand{}, bindingLayers: map[string][]ownedBinding{},
	}
	for _, binding := range e.manifest.Config.Keymaps {
		id, _ := bindingIdentity(binding)
		e.bindingLayers[id] = []ownedBinding{{owner: e.owner, binding: binding}}
	}
}

// cloneOwnership preserves hidden registrations for rejected callbacks and package loads.
func (e *engine) cloneOwnership() ownershipLayers {
	copy := ownershipLayers{owner: e.owner, callbackOwners: maps.Clone(e.callbackOwners), commandLayers: map[string][]ownedCommand{}, bindingLayers: map[string][]ownedBinding{}}
	for name, layers := range e.commandLayers {
		copy.commandLayers[name] = slices.Clone(layers)
		for index := range copy.commandLayers[name] {
			copy.commandLayers[name][index].command.Aliases = slices.Clone(layers[index].command.Aliases)
		}
	}
	for id, layers := range e.bindingLayers {
		copy.bindingLayers[id] = slices.Clone(layers)
	}
	return copy
}

// bindingIdentity resolves equivalent key notation to one owner-layer identity.
func bindingIdentity(binding keymap.Binding) (string, error) {
	keys, err := keymap.Parse(binding.Keys)
	if err != nil {
		return "", err
	}
	return binding.Buffer + "\x00" + binding.Mode + "\x00" + strings.Join(keys, "\x00"), nil
}

// setOwnedCommand replaces this owner's definition without losing earlier owners.
func (e *engine) setOwnedCommand(command Command) {
	command.Aliases = slices.Clone(command.Aliases)
	layers := slices.DeleteFunc(e.commandLayers[command.Name], func(layer ownedCommand) bool { return layer.owner == e.owner })
	e.commandLayers[command.Name] = append(layers, ownedCommand{owner: e.owner, command: command, order: e.serial})
	e.refreshOwnedCommand(command.Name)
}

// refreshOwnedCommand restores the visible command or its built-in fallback.
func (e *engine) refreshOwnedCommand(name string) {
	layers := e.commandLayers[name]
	index := slices.IndexFunc(e.manifest.Commands, func(command Command) bool { return command.Name == name })
	if len(layers) == 0 || layers[len(layers)-1].deleted {
		if len(layers) == 0 {
			delete(e.commandLayers, name)
		}
		if index >= 0 {
			e.manifest.Commands = slices.Delete(e.manifest.Commands, index, index+1)
		}
		e.rebuildCommandCatalog()
		return
	}
	command := layers[len(layers)-1].command
	command.Aliases = slices.Clone(command.Aliases)
	if index >= 0 {
		e.manifest.Commands[index] = command
	} else {
		e.manifest.Commands = append(e.manifest.Commands, command)
	}
	e.rebuildCommandCatalog()
}

// setOwnedBinding replaces this owner's mapping and exposes it above earlier owners. one that yields goes beneath what
// the user mapped the same keys to, in this mode or in all of them.
func (e *engine) setOwnedBinding(id string, binding keymap.Binding, yields bool) {
	layers := slices.DeleteFunc(e.bindingLayers[id], func(layer ownedBinding) bool { return layer.owner == e.owner })
	place := len(layers)
	if yields {
		everywhere := binding
		everywhere.Mode = "*"
		general, _ := bindingIdentity(everywhere)
		if !slices.ContainsFunc(layers, ofTheUser) && slices.ContainsFunc(e.bindingLayers[general], func(layer ownedBinding) bool { return ofTheUser(layer) && !layer.deleted }) {
			layers = slices.Insert(layers, 0, ownedBinding{owner: "config", binding: binding, deleted: true})
		}
		if i := slices.IndexFunc(layers, ofTheUser); i >= 0 {
			place = i
		}
	}
	e.bindingLayers[id] = slices.Insert(layers, place, ownedBinding{owner: e.owner, binding: binding, yields: yields})
	e.refreshOwnedBinding(id)
	if e.owner == "config" && binding.Mode == "*" {
		e.hideYielding(id)
	}
}

// ofTheUser reports whether config.yaml or init.lua says what these keys do.
func ofTheUser(layer ownedBinding) bool { return layer.owner == "config" }

// hideYielding takes the keys the user mapped in all modes from packages that offered them as a default in one.
func (e *engine) hideYielding(general string) {
	for _, id := range slices.Sorted(maps.Keys(e.bindingLayers)) {
		layers := e.bindingLayers[id]
		top := layers[len(layers)-1]
		if !top.yields {
			continue
		}
		everywhere := top.binding
		everywhere.Mode = "*"
		if same, _ := bindingIdentity(everywhere); same == general && id != general {
			e.bindingLayers[id] = append(layers, ownedBinding{owner: "config", binding: top.binding, deleted: true})
			e.refreshOwnedBinding(id)
		}
	}
}

// refreshOwnedBinding applies the top mapping while honoring explicit deletion layers.
func (e *engine) refreshOwnedBinding(id string) {
	same := func(binding keymap.Binding) bool {
		key, _ := bindingIdentity(binding)
		return key == id
	}
	e.manifest.Config.Keymaps = slices.DeleteFunc(e.manifest.Config.Keymaps, same)
	e.manifest.PackageKeys = slices.DeleteFunc(e.manifest.PackageKeys, same)
	layers := e.bindingLayers[id]
	if len(layers) == 0 {
		delete(e.bindingLayers, id)
		return
	}
	if top := layers[len(layers)-1]; !top.deleted {
		e.manifest.Config.Keymaps = append(e.manifest.Config.Keymaps, top.binding)
		if !ofTheUser(top) {
			e.manifest.PackageKeys = append(e.manifest.PackageKeys, top.binding)
		}
	}
}

// retainOwnerCallbacks keeps hidden definitions callable after another package unloads.
func (e *engine) retainOwnerCallbacks(retained, private map[string]bool) {
	for _, layers := range e.commandLayers {
		for _, layer := range layers {
			if !layer.deleted {
				retained[layer.command.Callback] = true
				if layer.command.Complete != "" {
					private[layer.command.Complete] = true
				}
			}
		}
	}
	for _, layers := range e.bindingLayers {
		for _, layer := range layers {
			if !layer.deleted {
				retained[layer.binding.Action] = true
			}
		}
	}
}

// removeOwnerRegistrations restores covered definitions and removes owned subscriptions.
// bindings the owner has no part in stay as they are, because refreshing one parses all of them.
func (e *engine) removeOwnerRegistrations(owner string) {
	for _, name := range slices.Sorted(maps.Keys(e.commandLayers)) {
		e.commandLayers[name] = slices.DeleteFunc(e.commandLayers[name], func(layer ownedCommand) bool { return layer.owner == owner })
		e.refreshOwnedCommand(name)
	}
	for _, id := range slices.Sorted(maps.Keys(e.bindingLayers)) {
		layers := e.bindingLayers[id]
		remaining := slices.DeleteFunc(layers, func(layer ownedBinding) bool {
			return layer.owner == owner || e.callbackOwners[layer.binding.Action] == owner
		})
		if len(remaining) == len(layers) {
			continue
		}
		e.bindingLayers[id] = remaining
		e.refreshOwnedBinding(id)
	}
	for name, ids := range e.events {
		e.events[name] = slices.DeleteFunc(ids, func(id string) bool { return e.callbackOwners[id] == owner })
	}
}
