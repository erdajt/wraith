package plugin

import (
	"cmp"
	"slices"
	"strings"
)

// rebuildCommandCatalog projects visible owned definitions over native command names.
func (e *engine) rebuildCommandCatalog() {
	var actions []string
	for action, enabled := range e.builtins {
		if enabled {
			actions = append(actions, action)
		}
	}
	entries := map[string]CommandEntry{}
	for _, entry := range NativeCommandCatalog(actions) {
		entries[entry.Binding.LookupName] = entry
	}

	var visible []ownedCommand
	for _, layers := range e.commandLayers {
		if len(layers) > 0 && !layers[len(layers)-1].deleted {
			visible = append(visible, layers[len(layers)-1])
		}
	}
	slices.SortFunc(visible, func(a, b ownedCommand) int {
		if order := cmp.Compare(a.order, b.order); order != 0 {
			return order
		}
		return strings.Compare(a.command.Name, b.command.Name)
	})
	for _, layer := range visible {
		command := layer.command
		entry := CommandEntry{
			Binding: command.Binding(), Complete: command.Complete, Description: command.Description,
			NeedsArgument: command.NeedsArgument, Optional: command.OptionalArgument, Bang: command.Bang,
			Own: command.Own, Private: command.Private, Direct: command.Direct, Leader: command.Leader, Choices: command.Choices,
		}
		entries[command.Name] = entry
		for _, alias := range command.Aliases {
			entry.Binding.LookupName = alias
			entries[alias] = entry
		}
	}

	catalog := make([]CommandEntry, 0, len(entries))
	for _, entry := range entries {
		catalog = append(catalog, entry)
	}
	slices.SortFunc(catalog, func(a, b CommandEntry) int {
		return strings.Compare(a.Binding.LookupName, b.Binding.LookupName)
	})
	e.manifest.CommandCatalog = catalog
	for action := range e.actions {
		if strings.HasPrefix(action, "command.") && !e.builtins[action] {
			delete(e.actions, action)
		}
	}
	for _, entry := range catalog {
		e.actions["command."+entry.Binding.LookupName] = true
	}
}
