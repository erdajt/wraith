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
	*b = Bindings{}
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
	said := make(map[string]any, len(b))
	for sequence, command := range b {
		said[sequence] = command
		if command == "" {
			said[sequence] = false
		}
	}
	return json.Marshal(said)
}

// LeaderBindings returns the sequences in use: those of the user over the default ones, each in place of the defaults it
// is, begins or goes on from. one that only repeats a default makes room as the default does.
func (c Config) LeaderBindings() map[string]string {
	defaults, bound := DefaultBindings(), map[string]string{}
	for sequence, command := range c.Bindings {
		if command != "" && command != defaults[sequence] {
			bound[sequence] = command
		}
	}
	own := slices.Collect(maps.Keys(bound))
	for sequence, command := range defaults {
		if said, named := c.Bindings[sequence]; named && said != command || !named && !c.DefaultBindings {
			continue
		}
		if !slices.ContainsFunc(own, func(other string) bool { return Overlap(sequence, other) }) {
			bound[sequence] = command
		}
	}
	return bound
}

// Overlap reports whether two sequences are the same or one begins the other.
func Overlap(left, right string) bool {
	return strings.HasPrefix(left+" ", right+" ") || strings.HasPrefix(right+" ", left+" ")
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

// validateBindings checks key sequences, actions and prefix conflicts.
func (c Config) validateBindings() error {
	if c.Leader != "space" && utf8.RuneCountInString(c.Leader) != 1 {
		return fmt.Errorf("leader must be space or one character")
	}

	for sequence, command := range c.Bindings {
		if command != "" && strings.TrimSpace(command) == "" {
			return fmt.Errorf("invalid command binding: %q", sequence)
		}
		if err := ValidSequence(sequence); err != nil {
			return err
		}

	}
	bound := c.LeaderBindings()
	for sequence := range bound {
		for other := range bound {
			if strings.HasPrefix(other, sequence+" ") {
				return fmt.Errorf("binding %q conflicts with prefix of %q", sequence, other)
			}
		}
	}

	return nil
}
