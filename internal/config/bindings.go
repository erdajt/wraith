package config

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/erdajt/wraith/internal/keymap"
	"gopkg.in/yaml.v3"
)

// Bindings are the commands of leader sequences. one without a command, false in a file, takes a default away.
type Bindings map[string]string

func (b *Bindings) UnmarshalJSON(text []byte) error {
	var given map[string]any
	if err := json.Unmarshal(text, &given); err != nil {
		return err
	}
	return b.take(given)
}

func (b *Bindings) UnmarshalYAML(node *yaml.Node) error {
	var given map[string]any
	if err := node.Decode(&given); err != nil {
		return err
	}
	return b.take(given)
}

func (b *Bindings) take(given map[string]any) error {
	*b = nil
	if given != nil {
		*b = Bindings{}
	}
	for sequence, value := range given {
		command, words := value.(string)
		if !words && value != nil && value != false {
			return fmt.Errorf("binding %q names a command, or is false for none", sequence)
		}
		if command == "false" {
			command = ""
		}
		(*b)[sequence] = command
	}
	return nil
}

// MarshalJSON writes a sequence without a command as false.
func (b Bindings) MarshalJSON() ([]byte, error) {
	if b == nil {
		return []byte("null"), nil
	}
	said := make(map[string]any, len(b))
	for sequence, command := range b {
		said[sequence] = command
		if command == "" {
			said[sequence] = false
		}
	}
	return json.Marshal(said)
}

// lay puts sequences over others: each replaces those it is, begins or goes on from.
func (b Bindings) lay(over Bindings) Bindings {
	laid := Bindings{}
	for sequence, command := range b {
		_, named := over[sequence]
		if !named && command != "" && !over.conflicts(sequence) {
			laid[sequence] = command
		}
	}
	for sequence, command := range over {
		if command != "" {
			laid[sequence] = command
		}
	}
	return laid
}

func (b Bindings) conflicts(sequence string) bool {
	for other, command := range b {
		if command != "" && (strings.HasPrefix(sequence+" ", other+" ") || strings.HasPrefix(other+" ", sequence+" ")) {
			return true
		}
	}
	return false
}

// layBindings puts the sequences of a file over the default ones. in an older file they were all there were, so one
// that lacks a default keeps none.
func (c *Config) layBindings(alone bool) {
	defaults := Bindings(DefaultBindings())
	if alone && !maps.Equal(defaults.lay(c.Bindings), Bindings{}.lay(c.Bindings)) {
		c.DefaultBindings = false
	}
	if !c.DefaultBindings {
		defaults = nil
	}
	c.Bindings = defaults.lay(c.Bindings)
}

// withRemoved names the default sequences that are not in use, as a file has to.
func (c Config) withRemoved() Bindings {
	written := maps.Clone(c.Bindings)
	for sequence := range DefaultBindings() {
		if c.DefaultBindings && !c.Bindings.conflicts(sequence) {
			if written == nil {
				written = Bindings{}
			}
			written[sequence] = ""
		}
	}
	return written
}

// UseDefaultBindings puts the default sequences under those in use, or takes them away.
func (c Config) UseDefaultBindings(use bool) Config {
	defaults := Bindings(DefaultBindings())
	if use && !c.DefaultBindings {
		c.Bindings = defaults.lay(c.Bindings)
	}
	if !use && c.DefaultBindings {
		c.Bindings = maps.Clone(c.Bindings)
		maps.DeleteFunc(c.Bindings, func(sequence, command string) bool { return defaults[sequence] == command })
	}
	c.DefaultBindings = use
	return c
}

// ChangedBindings settles the sequences of a configuration made from another by setting a path: a map of them goes over
// the default ones, and a single one over those that were there.
func (c *Config) ChangedBindings(before Config, path string) {
	if path == "bindings" {
		c.layBindings(false)
		return
	}
	changed := Bindings{}
	for sequence, command := range c.Bindings {
		if old, there := before.Bindings[sequence]; !there || old != command {
			changed[sequence] = command
		}
	}
	c.Bindings = c.Bindings.lay(changed)
}

// DefaultBindings returns the default leader sequences and their actions.
func DefaultBindings() map[string]string {
	return map[string]string{"m": "model", "s": "settings", "e": "edit", "h": "help", "c e": "edit-response", "c c": "compact", "c n": "clear", "c s": "resume", "c a": "archives", "i": "instructions", "p": "pins", "t": "think"}
}

// retiredCommands maps removed duplicate names to the command that kept the behaviour.
var retiredCommands = map[string]string{"models": "model", "providers": "provider", "chats": "resume", "sessions": "resume", "memory": "instructions", "new": "clear"}

// removedCommands are names that no longer run anything: what they did is a setting now.
var removedCommands = []string{"thinking"}

// renameRetiredCommands points saved leader bindings and keymap actions at the surviving names and drops
// the ones whose command is gone, so a configuration written by an older build still loads and works.
func (c *Config) renameRetiredCommands() {
	for sequence, command := range c.Bindings {
		name, argument, _ := strings.Cut(command, " ")
		if current, ok := retiredCommands[name]; ok {
			c.Bindings[sequence] = strings.TrimSpace(current + " " + argument)
		}
		if slices.Contains(removedCommands, name) {
			delete(c.Bindings, sequence)
		}
	}
	c.Keymaps = slices.DeleteFunc(c.Keymaps, func(binding keymap.Binding) bool {
		return slices.Contains(removedCommands, strings.TrimPrefix(binding.Action, "command.")) && strings.HasPrefix(binding.Action, "command.")
	})
	for i, binding := range c.Keymaps {
		if current, ok := retiredCommands[strings.TrimPrefix(binding.Action, "command.")]; ok && strings.HasPrefix(binding.Action, "command.") {
			c.Keymaps[i].Action = "command." + current
		}
	}
}

// ValidSequence checks the keys that follow the leader.
func ValidSequence(sequence string) error {
	keys := strings.Fields(sequence)
	if len(keys) == 0 || strings.Join(keys, " ") != sequence {
		return fmt.Errorf("invalid command binding: %q", sequence)
	}
	for _, key := range keys {
		if utf8.RuneCountInString(key) != 1 || key == "/" {
			return fmt.Errorf("binding keys must be single characters other than /: %q", sequence)
		}
	}
	return nil
}

// validateBindings checks key sequences, nonempty actions and prefix conflicts.
func (c Config) validateBindings() error {
	if c.Leader != "space" && utf8.RuneCountInString(c.Leader) != 1 {
		return fmt.Errorf("leader must be space or one character")
	}

	for sequence, command := range c.Bindings {
		if strings.TrimSpace(command) == "" {
			return fmt.Errorf("invalid command binding: %q", sequence)
		}
		if err := ValidSequence(sequence); err != nil {
			return err
		}

		for other := range c.Bindings {
			if strings.HasPrefix(other, sequence+" ") {
				return fmt.Errorf("binding %q conflicts with prefix of %q", sequence, other)
			}
		}
	}

	return nil
}
