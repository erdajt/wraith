// Package files finds files by name and by what they hold.
package files

import (
	"errors"
	"fmt"
	"regexp"
	"regexp/syntax"
	"strings"
	"unicode/utf8"

	"github.com/erdajt/wraith/internal/regexutil"
)

// Glob matches paths written with slashes. one without a slash in it matches a name in any folder.
type Glob struct {
	name       bool
	literal    string
	suffix     string
	expression *regexp.Regexp
}

var posix = regexp.MustCompile(`^\[:(?:alnum|alpha|blank|cntrl|digit|graph|lower|print|punct|space|upper|xdigit):\]`)

// Compile reads a glob, in which a * stays within a folder, ** goes through folders and {a,b} is either.
func Compile(pattern string) (Glob, error) {
	if pattern == "" || len(pattern) > 1024 || !utf8.ValidString(pattern) {
		return Glob{}, errors.New("a glob is text of 1 to 1024 bytes")
	}
	name := !strings.Contains(pattern, "/")
	return compile(strings.TrimPrefix(strings.TrimPrefix(pattern, "./"), "/"), name, true)
}

func compile(pattern string, name, braces bool) (Glob, error) {
	special := `*?[\`
	if braces {
		special += "{}"
	}
	g := Glob{name: name}
	if !strings.ContainsAny(pattern, special) {
		g.literal = pattern
		return g, nil
	}
	if name && pattern[0] == '*' && len(pattern) > 1 && !strings.ContainsAny(pattern[1:], special) {
		g.suffix = pattern[1:]
		return g, nil
	}

	body, err := translate([]rune(pattern), braces)
	if err != nil {
		return g, err
	}
	expression := `\A(?s:` + body + `)\z`
	if _, err := regexutil.Size(expression); err != nil {
		return g, err
	}
	g.expression, err = regexp.Compile(expression)
	return g, err
}

// Match tells whether a path is one the glob stands for.
func (g Glob) Match(path string) bool {
	if g.name {
		path = path[strings.LastIndexByte(path, '/')+1:]
	}
	switch {
	case g.expression != nil:
		return g.expression.MatchString(path)
	case g.suffix != "":
		return strings.HasSuffix(path, g.suffix)
	default:
		return path == g.literal
	}
}

// translate writes a glob as a regular expression.
func translate(input []rune, braces bool) (string, error) {
	var out strings.Builder
	depth := 0
	for i := 0; i < len(input); i++ {
		switch c := input[i]; {
		case c == '*':
			end := i
			for end < len(input) && input[end] == '*' {
				end++
			}
			folders := end-i > 1 && (i == 0 || strings.ContainsRune("/{,", input[i-1]))
			switch {
			case folders && (end == len(input) || depth > 0 && strings.ContainsRune(",}", input[end])):
				out.WriteString(".+")
			case folders && input[end] == '/':
				out.WriteString("(?:.*/)?")
				end++
			default:
				out.WriteString("[^/]*")
			}
			i = end - 1
		case c == '?':
			out.WriteString("[^/]")
		case c == '[':
			class, end := class(input, i+1)
			if end < 0 {
				return "", errors.New("the glob has a [ that does not close or a range that is none")
			}
			out.WriteString(class)
			i = end
		case c == '\\':
			if i++; i == len(input) {
				return "", errors.New(`the glob ends in a \`)
			}
			out.WriteString(regexp.QuoteMeta(string(input[i])))
		case c == '{' && braces:
			depth++
			out.WriteString("(?:")
		case c == '}' && depth > 0:
			depth--
			out.WriteString(")")
		case c == ',' && depth > 0:
			out.WriteString("|")
		default:
			out.WriteString(regexp.QuoteMeta(string(c)))
		}
	}
	if depth > 0 {
		return "", errors.New("the glob has an unclosed {")
	}
	return out.String(), nil
}

// class writes the characters between brackets and says where they end, or -1 when they do not. none is a slash.
func class(input []rune, from int) (string, int) {
	var out strings.Builder
	out.WriteString("[")
	plain := func(c rune) {
		if strings.ContainsRune(`\[]^-&`, c) {
			out.WriteByte('\\')
		}
		out.WriteRune(c)
	}

	i := from
	if i < len(input) && (input[i] == '!' || input[i] == '^') {
		out.WriteString("^/")
		i++
	}
	for first := i; i < len(input); i++ {
		switch c := input[i]; {
		case c == ']' && i > first:
			return within(out.String()+"]", i)
		case c == '[' && i+1 < len(input) && input[i+1] == ':':
			named := posix.FindString(string(input[i:]))
			if named == "" {
				return "", -1
			}
			out.WriteString(named)
			i += len(named) - 1
		case c == '-' && i > first && i+1 < len(input) && input[i+1] != ']':
			out.WriteString("-")
		case c == '\\' && i+1 < len(input):
			i++
			plain(input[i])
		default:
			plain(c)
		}
	}
	return "", -1
}

// within takes the slash out of a class of characters, which may be in a range or a named one.
func within(class string, end int) (string, int) {
	parsed, err := syntax.Parse(class, syntax.Perl)
	if err != nil {
		return "", -1
	}
	ranges := parsed.Rune
	if parsed.Op == syntax.OpLiteral {
		ranges = []rune{ranges[0], ranges[0]}
	} else if parsed.Op != syntax.OpCharClass {
		return class, end
	}

	var out strings.Builder
	for i := 0; i < len(ranges); i += 2 {
		for _, part := range [][2]rune{{ranges[i], min(ranges[i+1], '/'-1)}, {max(ranges[i], '/'+1), ranges[i+1]}} {
			if part[0] <= part[1] {
				fmt.Fprintf(&out, `\x{%x}-\x{%x}`, part[0], part[1])
			}
		}
	}
	if out.Len() == 0 {
		return `[^\x{0}-\x{10ffff}]`, end
	}
	return "[" + out.String() + "]", end
}
