package plugin

import (
	"errors"
	"regexp"
	"slices"
	"strings"
)

// CommandEntry describes one visible exact token and its shared command definition.
type CommandEntry struct {
	Binding       CommandBinding
	Complete      string
	Description   string
	NeedsArgument bool
	Optional      bool
	Bang          bool
	Own, Private  bool
	Direct        bool
	Leader        string
	Choices       []CommandChoice
}

// ErrUnknownCommand is that no command has a name.
var ErrUnknownCommand = errors.New("unknown command")

// DirectCommand finds the command that takes a line of the prompt whose word after the slash is no command.
func (m Manifest) DirectCommand() (CommandEntry, bool) {
	for _, entry := range m.CommandCatalog {
		if entry.Direct && entry.Binding.LookupName == entry.Binding.Name {
			return entry, true
		}
	}
	return CommandEntry{}, false
}

// PromptCommand finds the command that takes a prompt in place of the assistant, the first one that was registered.
func (m Manifest) PromptCommand(prompt string) (string, bool) {
	for _, command := range m.Commands {
		if command.Prompt == "" {
			continue
		}
		if taken, err := regexp.MatchString(command.Prompt, prompt); err != nil || taken {
			return command.Name, true
		}
	}
	return "", false
}

// NamesCommand reports whether an action has the form of a command, which may belong to a package that is not loaded.
func NamesCommand(action string) bool {
	name, command := strings.CutPrefix(action, "command.")
	return command && len(name) <= 80 && commandName.MatchString(name)
}

// NativeCommandCatalog builds sorted native entries from the host's action names.
func NativeCommandCatalog(actions []string) []CommandEntry {
	var names []string
	for _, action := range actions {
		name, command := strings.CutPrefix(action, "command.")
		if command && len(name) <= 80 && (commandName.MatchString(name) || name == "?") {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	names = slices.Compact(names)
	catalog := make([]CommandEntry, 0, len(names))
	for _, name := range names {
		catalog = append(catalog, CommandEntry{Binding: CommandBinding{Kind: "native", Name: name, LookupName: name}})
	}
	return catalog
}

// LookupCommand reads an exact token from the sorted accepted catalog.
func (m Manifest) LookupCommand(token string) (CommandEntry, bool) {
	index, found := slices.BinarySearchFunc(m.CommandCatalog, token, func(entry CommandEntry, token string) int {
		return strings.Compare(entry.Binding.LookupName, token)
	})
	if !found {
		return CommandEntry{}, false
	}
	return m.CommandCatalog[index], true
}

// ResolveCommand gives exact names precedence over one optional plugin bang suffix.
func (m Manifest) ResolveCommand(token string) (CommandEntry, bool, error) {
	if entry, found := m.LookupCommand(token); found {
		return entry, false, nil
	}
	if !strings.HasSuffix(token, "!") {
		return CommandEntry{}, false, ErrUnknownCommand
	}
	if strings.HasSuffix(token, "!!") {
		return CommandEntry{}, false, errors.New("command does not accept bang")
	}
	entry, found := m.LookupCommand(strings.TrimSuffix(token, "!"))
	if !found {
		return CommandEntry{}, false, ErrUnknownCommand
	}
	if entry.Binding.Kind != "plugin" || !entry.Bang || strings.HasSuffix(entry.Binding.Name, "!") {
		return CommandEntry{}, false, errors.New("command does not accept bang")
	}
	return entry, true, nil
}
