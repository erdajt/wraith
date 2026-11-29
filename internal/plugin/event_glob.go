package plugin

import (
	"errors"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/erdajt/wraith/internal/regexutil"
)

type eventGlobParser struct {
	input        []rune
	offset       int
	alternatives int
}

// validateEventPattern checks text bounds without compiling a pattern.
func validateEventPattern(pattern string) error {
	if len(pattern) > 1024 || !utf8.ValidString(pattern) {
		return errors.New("event pattern requires valid utf-8 within 1024 bytes")
	}
	for _, character := range pattern {
		if character < 32 || character == 127 {
			return errors.New("event pattern cannot contain C0 or DEL characters")
		}
	}
	return nil
}

// compileEventGlob translates bounded subject globs without exposing regular expression syntax.
func compileEventGlob(pattern string) (*regexp.Regexp, error) {
	if err := validateEventPattern(pattern); err != nil {
		return nil, err
	}
	parser := eventGlobParser{input: []rune(pattern), alternatives: 1}
	body, err := parser.sequence(0)
	if err != nil {
		return nil, err
	}
	expression := `\A(?:` + body + `)\z`
	if _, err := regexutil.Size(expression); err != nil {
		return nil, err
	}
	return regexp.Compile(expression)
}

// sequence preserves alternatives as groups instead of expanding their combinations.
func (p *eventGlobParser) sequence(depth int) (string, error) {
	var expression strings.Builder
	for p.offset < len(p.input) {
		character := p.input[p.offset]
		p.offset++
		switch character {
		case '{':
			if depth >= 8 {
				return "", errors.New("event pattern brace nesting exceeds 8")
			}
			group, err := p.sequence(depth + 1)
			if err != nil {
				return "", err
			}
			expression.WriteString("(?:" + group + ")")
		case '}':
			if depth == 0 {
				return "", errors.New("event pattern has an unmatched closing brace")
			}
			return expression.String(), nil
		case ',':
			p.alternatives++
			if p.alternatives > 64 {
				return "", errors.New("event pattern exceeds 64 syntactic branches")
			}
			expression.WriteByte('|')
		case '[':
			class, err := p.class()
			if err != nil {
				return "", err
			}
			expression.WriteString(class)
		case '\\':
			if p.offset == len(p.input) {
				return "", errors.New("event pattern has a dangling escape")
			}
			expression.WriteString(regexp.QuoteMeta(string(p.input[p.offset])))
			p.offset++
		case '*':
			for p.offset < len(p.input) && p.input[p.offset] == '*' {
				p.offset++
			}
			expression.WriteString(".*")
		case '?':
			expression.WriteByte('.')
		default:
			expression.WriteString(regexp.QuoteMeta(string(character)))
		}
	}
	if depth != 0 {
		return "", errors.New("event pattern has an unclosed brace")
	}
	return expression.String(), nil
}

// class validates ranges before quoting members so regex class extensions stay unavailable.
func (p *eventGlobParser) class() (string, error) {
	type member struct {
		value   rune
		escaped bool
	}
	var members []member
	negated, closed := false, false
	if p.offset < len(p.input) && p.input[p.offset] == '^' {
		negated = true
		p.offset++
	}
	for p.offset < len(p.input) {
		character := p.input[p.offset]
		p.offset++
		if character == ']' && len(members) > 0 {
			closed = true
			break
		}
		if character == '[' {
			return "", errors.New("event pattern class brackets must be escaped")
		}
		escaped := character == '\\'
		if escaped {
			if p.offset == len(p.input) {
				return "", errors.New("event pattern class has a dangling escape")
			}
			character = p.input[p.offset]
			p.offset++
		}
		if !escaped && character == '&' && len(members) > 0 {
			previous := members[len(members)-1]
			if previous.value == '&' && !previous.escaped {
				return "", errors.New("event pattern does not support class intersections")
			}
		}
		members = append(members, member{value: character, escaped: escaped})
	}
	if !closed {
		return "", errors.New("event pattern has an unclosed character class")
	}

	var expression strings.Builder
	expression.WriteByte('[')
	if negated {
		expression.WriteByte('^')
	}
	writeMember := func(character rune) {
		if character == '-' {
			expression.WriteString(`\-`)
		} else {
			expression.WriteString(regexp.QuoteMeta(string(character)))
		}
	}
	for index := 0; index < len(members); {
		current := members[index]
		if current.value == '-' && !current.escaped {
			if index != 0 && index != len(members)-1 {
				return "", errors.New("event pattern has an incomplete character range")
			}
			writeMember(current.value)
			index++
			continue
		}
		if index+2 < len(members) && members[index+1].value == '-' && !members[index+1].escaped {
			end := members[index+2].value
			if end == '-' && !members[index+2].escaped {
				return "", errors.New("event pattern has an incomplete character range")
			}
			if current.value > end {
				return "", errors.New("event pattern character range is reversed")
			}
			writeMember(current.value)
			expression.WriteByte('-')
			writeMember(end)
			index += 3
			continue
		}
		writeMember(current.value)
		index++
	}
	expression.WriteByte(']')
	return expression.String(), nil
}
