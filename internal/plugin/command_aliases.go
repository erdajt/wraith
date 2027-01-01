package plugin

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	lua "github.com/yuin/gopher-lua"
)

var commandAlias = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9-]*(\.[A-Za-z0-9-]+)*!?$`)

// validateCanonicalCommand prevents alias spellings from addressing owned definitions.
func (e *engine) validateCanonicalCommand(name string) error {
	if len(name) > 80 || !commandName.MatchString(name) {
		return errors.New("invalid canonical command name")
	}
	if len(e.commandLayers[name]) > 0 {
		return nil
	}

	for _, layers := range e.commandLayers {
		for _, layer := range layers {
			if !layer.deleted && slices.Contains(layer.command.Aliases, name) {
				return errors.New("command mutation requires its canonical name, not an alias")
			}
		}
	}
	return nil
}

// decodeCommandAliases reads a dense string array without invoking table hooks.
func decodeCommandAliases(value lua.LValue) ([]string, error) {
	table, ok := value.(*lua.LTable)
	if !ok || table.Metatable != lua.LNil {
		return nil, errors.New("command aliases require a plain string array")
	}

	var entries [8]string
	count := 0
	valid := true
	table.ForEach(func(key, value lua.LValue) {
		index, numbered := key.(lua.LNumber)
		alias, text := value.(lua.LString)
		if !numbered || !text || index < 1 || index > 8 || index != lua.LNumber(int(index)) {
			valid = false
			return
		}
		entries[int(index)-1] = string(alias)
		count++
	})
	if !valid || count > 8 {
		return nil, errors.New("command aliases require at most 8 consecutive string entries")
	}
	aliases := append([]string(nil), entries[:count]...)
	if err := validateCommandAliases(aliases); err != nil {
		return nil, err
	}
	return aliases, nil
}

// validateCommandAliases checks the spelling and uniqueness of declared aliases.
func validateCommandAliases(aliases []string) error {
	if len(aliases) > 8 {
		return errors.New("command alias limit reached")
	}
	seen := make(map[string]bool, len(aliases))
	for _, alias := range aliases {
		if len(alias) > 80 || !commandAlias.MatchString(alias) || seen[alias] {
			return errors.New("invalid or duplicate command alias")
		}
		seen[alias] = true
	}
	return nil
}

// validateCommandRegistration reserves names and capacity before allocating a callback.
func (e *engine) validateCommandRegistration(command Command, replace bool) error {
	if len(command.Name) > 80 || !commandName.MatchString(command.Name) || command.Bang && strings.HasSuffix(command.Name, "!") {
		return errors.New("invalid command name or bang option")
	}
	if e.actions["command."+command.Name] && !replace {
		return fmt.Errorf("duplicate command: %s", command.Name)
	}
	if err := validateCommandAliases(command.Aliases); err != nil {
		return err
	}

	canonical := map[string]bool{command.Name: true}
	visible := map[string]bool{command.Name: true}
	retainedAliases := map[string]bool{}
	tokens := map[string]bool{}
	var nativeActions []string
	for action, enabled := range e.builtins {
		if enabled {
			nativeActions = append(nativeActions, action)
		}
	}
	for _, entry := range NativeCommandCatalog(nativeActions) {
		tokens[entry.Binding.LookupName] = true
	}
	for name, layers := range e.commandLayers {
		if len(layers) == 0 {
			continue
		}
		canonical[name] = true
		if name != command.Name && !layers[len(layers)-1].deleted {
			visible[name] = true
		}
		for _, layer := range layers {
			if layer.deleted || name == command.Name && layer.owner == e.owner {
				continue
			}
			if command.Direct && layer.command.Direct && name != command.Name {
				return fmt.Errorf("/%s already takes what is no command", name)
			}
			for _, alias := range layer.command.Aliases {
				retainedAliases[alias] = true
				tokens[alias] = true
			}
		}
	}
	if retainedAliases[command.Name] {
		return errors.New("command name is reserved by a retained alias")
	}
	for name := range canonical {
		tokens[name] = true
	}

	names := append([]string{command.Name}, command.Aliases...)
	for index, name := range names {
		if index > 0 {
			if canonical[name] {
				return errors.New("command alias is reserved by a retained command")
			}
			if !replace && (retainedAliases[name] || e.builtins["command."+name]) {
				return errors.New("command alias replacement requires replace")
			}
		}
		parent, _, dotted := strings.Cut(name, ".")
		if dotted && e.builtins["command."+parent] && !visible[parent] && !(replace && e.builtins["command."+name]) {
			return errors.New("command name has a reserved native parent")
		}
		tokens[name] = true
	}
	if len(canonical) > 128 {
		return errors.New("retained command limit reached")
	}
	if len(tokens) > 512 {
		return errors.New("retained command token limit reached")
	}
	return nil
}
