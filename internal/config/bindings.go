package config

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// DefaultBindings returns the default leader sequences and their actions.
func DefaultBindings() map[string]string {
	return map[string]string{"j": "jobs", "a": "agents", "v": "thinking", "b": "blocks", "m": "model", "s": "settings", "e": "edit", "h": "help", "c e": "edit-response", "c c": "compact", "c n": "clear", "c s": "resume", "c a": "archives", "i": "instructions", "p": "pins", "t": "think", "r": "history"}
}

// retiredCommands maps removed duplicate names to the command that kept the behaviour.
var retiredCommands = map[string]string{"models": "model", "providers": "provider", "chats": "resume", "sessions": "resume", "memory": "instructions", "new": "clear"}

// renameRetiredCommands points saved leader bindings and keymap actions at the surviving names,
// so a configuration written before the duplicates were removed still loads and works.
func (c *Config) renameRetiredCommands() {
	for sequence, command := range c.Bindings {
		name, argument, _ := strings.Cut(command, " ")
		if current, ok := retiredCommands[name]; ok {
			c.Bindings[sequence] = strings.TrimSpace(current + " " + argument)
		}
	}
	for i, binding := range c.Keymaps {
		if current, ok := retiredCommands[strings.TrimPrefix(binding.Action, "command.")]; ok && strings.HasPrefix(binding.Action, "command.") {
			c.Keymaps[i].Action = "command." + current
		}
	}
}

// validateBindings checks key sequences, nonempty actions and prefix conflicts.
func (c Config) validateBindings() error {
	if c.Leader != "space" && utf8.RuneCountInString(c.Leader) != 1 {
		return fmt.Errorf("leader must be space or one character")
	}

	for sequence, command := range c.Bindings {
		keys := strings.Fields(sequence)
		if len(keys) == 0 || strings.Join(keys, " ") != sequence || strings.TrimSpace(command) == "" {
			return fmt.Errorf("invalid command binding: %q", sequence)
		}

		for _, key := range keys {
			if utf8.RuneCountInString(key) != 1 || key == "/" {
				return fmt.Errorf("binding keys must be single characters other than /: %q", sequence)
			}
		}

		for other := range c.Bindings {
			if strings.HasPrefix(other, sequence+" ") {
				return fmt.Errorf("binding %q conflicts with prefix of %q", sequence, other)
			}
		}
	}

	return nil
}
