package plugin

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	lua "github.com/yuin/gopher-lua"
)

// maxCommandChoices bounds the words one command offers for its argument.
const maxCommandChoices = 256

// decodeCommandChoices reads the words a command offers for the start of its argument: each a word, or a word and
// what it does.
func decodeCommandChoices(value lua.LValue) ([]CommandChoice, error) {
	table, ok := value.(*lua.LTable)
	if !ok || table.Metatable != lua.LNil {
		return nil, errors.New("command completions require a plain array")
	}
	count := table.Len()
	if count > maxCommandChoices {
		return nil, fmt.Errorf("a command offers at most %d completions", maxCommandChoices)
	}
	named := 0
	table.ForEach(func(lua.LValue, lua.LValue) { named++ })
	if named != count {
		return nil, errors.New("command completions require a plain array")
	}

	choices, seen := make([]CommandChoice, 0, count), map[string]bool{}
	for i := 1; i <= count; i++ {
		var choice CommandChoice
		switch entry := table.RawGetInt(i).(type) {
		case lua.LString:
			choice.Text = string(entry)
		case *lua.LTable:
			text, worded := entry.RawGetInt(1).(lua.LString)
			detail, described := entry.RawGetInt(2).(lua.LString)
			if !worded || entry.Len() > 2 || entry.Len() == 2 && !described {
				return nil, errors.New("a command completion is a word, or a word and what it does")
			}
			choice.Text, choice.Detail = string(text), string(detail)
		default:
			return nil, errors.New("a command completion is a word, or a word and what it does")
		}
		word := func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }
		if choice.Text == "" || len(choice.Text) > 64 || !utf8.ValidString(choice.Text) || strings.ContainsFunc(choice.Text, word) {
			return nil, errors.New("a command completion is one word of at most 64 bytes")
		}
		if len(choice.Detail) > 160 || !utf8.ValidString(choice.Detail) || strings.ContainsFunc(choice.Detail, unicode.IsControl) {
			return nil, errors.New("what a command completion does is one line of at most 160 bytes")
		}
		if seen[choice.Text] {
			return nil, errors.New("a command completion is offered once: " + choice.Text)
		}
		seen[choice.Text] = true
		choices = append(choices, choice)
	}
	return choices, nil
}
