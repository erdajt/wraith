package ui

import (
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/plugin"
)

// PluginActions lists host actions available to configuration without executing them.
func PluginActions() []string {
	catalog := (&App{conversation: &conversation{}}).builtinActions()
	names := make([]string, 0, len(catalog))
	for name := range catalog {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// ValidatePlugin checks a complete candidate against the same registry used by the workspace.
func ValidatePlugin(m plugin.Manifest) error {
	if err := m.Config.Validate(); err != nil {
		return err
	}
	a := &App{conversation: &conversation{}}
	a.actions = a.pluginActions(m)
	_, err := a.buildKeymaps(m.Config)
	return err
}

// pluginActions adds generation-local callbacks and commands to the host action table.
func (a *App) pluginActions(m plugin.Manifest) map[string]action {
	actions := a.builtinActions()
	for _, id := range m.Callbacks {
		actions[id] = action{"lua callback", func(arg string) tea.Cmd { return a.callPlugin(id, "", arg) }}
	}
	for _, command := range m.CommandCatalog {
		if command.Binding.Kind != "plugin" {
			continue
		}
		actions["command."+command.Binding.LookupName] = action{command.Description, func(arg string) tea.Cmd {
			return a.callPluginCommand(command, arg, command.Binding.LookupName, "action", false)
		}}
	}
	return actions
}

// idleCommand tells of a command of the core that has nothing to act on: without a tool nothing is ever waited for.
func (a *App) idleCommand(entry plugin.CommandEntry) bool {
	return entry.Binding.Kind == "native" && entry.Binding.Name == "background" && len(a.pluginManifest.Tools) == 0
}

// pluginCommands merges user commands while preserving dotted-child completion rules.
func (a *App) pluginCommands(query string) []commandSpec {
	choices := map[string]commandSpec{}
	parent, _, dotted := strings.Cut(query, ".")
	for _, entry := range a.pluginManifest.CommandCatalog {
		token := entry.Binding.LookupName
		if a.idleCommand(entry) {
			continue
		}
		name := token
		if !dotted {
			name, _, _ = strings.Cut(token, ".")
		} else if !strings.HasPrefix(token, parent+".") {
			continue
		}
		if !strings.HasPrefix(name, query) {
			continue
		}

		choice := a.commandPresentation(entry)
		choice.Name = name
		if _, exists := choices[name]; !exists || name == token {
			choices[name] = choice
		}
	}
	if command, bang, err := a.resolvePluginCommand(query); err == nil && bang {
		choices[query] = commandSpec{Name: query, Description: command.Description, NeedsArgument: command.NeedsArgument}
	}
	matches := make([]commandSpec, 0, len(choices))
	for _, choice := range choices {
		matches = append(matches, choice)
	}
	slices.SortStableFunc(matches, func(a, b commandSpec) int {
		if a.Name == b.Name {
			return 0
		}
		if a.Name == query {
			return -1
		}
		if b.Name == query {
			return 1
		}
		return strings.Compare(a.Name, b.Name)
	})
	return matches
}

// commandPresentation combines accepted identity with native display hints.
func (a *App) commandPresentation(entry plugin.CommandEntry) commandSpec {
	name := entry.Binding.LookupName
	choice := commandSpec{Name: name, Description: entry.Description, NeedsArgument: entry.NeedsArgument}
	if entry.Binding.Kind != "native" {
		return choice
	}

	for _, hint := range matchingCommands(name) {
		if hint.Name == name {
			return hint
		}
	}
	if action, found := a.actions["command."+name]; found {
		choice.Description = action.description
	}
	return choice
}

// PluginError reports a configuration that could not be loaded. what ran before it goes on, and where nothing did,
// nothing is sent. one that only waits for a package goes on waiting.
func (a *App) PluginError(err error) {
	if a.withheld() != "" && !a.pluginManifest.Installing {
		a.withhold(err.Error())
		a.refusesToSend()
		return
	}
	a.keepsConfiguration(err)
}

// keepsConfiguration tells why a loaded configuration is not taken. it is no reason to send nothing, nor a better one
// than the load that failed before.
func (a *App) keepsConfiguration(err error) {
	a.notice = "configuration unchanged: " + scriptFault(err.Error())
}
