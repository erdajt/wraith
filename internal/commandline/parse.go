package commandline

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

// Command separates a command name from its unchanged argument payload.
type Command struct {
	Name     string
	Argument string
}

// Parse removes one input prefix and separator whitespace without interpreting arguments.
func Parse(line string) Command {
	line = strings.TrimLeft(line, " \t")
	if len(line) > 0 && (line[0] == ':' || line[0] == '/') {
		line = strings.TrimLeft(line[1:], " \t")
	}

	index := strings.IndexAny(line, " \t")
	if index < 0 {
		return Command{Name: line}
	}
	return Command{Name: line[:index], Argument: strings.TrimLeft(line[index:], " \t")}
}

// ValidateArgument rejects payloads that cannot reach a plugin callback intact.
func ValidateArgument(argument string) error {
	return validate(argument, 8192)
}

// ValidatePrompt rejects a prompt that a command cannot take whole.
func ValidatePrompt(prompt string) error {
	return validate(prompt, 64<<10)
}

func validate(argument string, limit int) error {
	if len(argument) > limit {
		return fmt.Errorf("command argument exceeds %d bytes", limit)
	}
	if !utf8.ValidString(argument) {
		return errors.New("command argument is not valid utf-8")
	}
	return nil
}
