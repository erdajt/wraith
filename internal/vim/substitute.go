package vim

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const address = `(?:\d+|[.$]|'[<>])?(?:[-+]\d*)*`

var (
	substitution = regexp.MustCompile(`^[ \t:]*(?:(%)|(` + address + `)(?:(,)(` + address + `))?)[ \t]*s([^\pL\pN\s\-._!"|\\])`)
	addressParts = regexp.MustCompile(`^\d+|^[.$]|^'[<>]|[-+]\d*`)
)

// Substitutes reports whether a command line changes text with s, for example %s/old/new/g.
func Substitutes(line string) bool { return substitution.MatchString(line) }

// substitute runs such a line and leaves what it did, or why it did nothing, in Notice.
func (b *Buffer) substitute(line string) {
	notice, err := b.replaceMatches(line)
	if b.Mode = "normal"; err != nil {
		notice, b.failed = err.Error(), true
	}
	b.Notice, b.toEnd, b.vertical = notice, false, false
	b.clamp()
}

// replaceMatches changes the lines a substitution names and tells how much it changed.
func (b *Buffer) replaceMatches(line string) (string, error) {
	parts := substitution.FindStringSubmatch(line)
	if parts == nil {
		return "", errors.New("not a substitution: " + line)
	}
	first, last, err := b.lineRange(parts)
	if err != nil {
		return "", err
	}

	pattern, rest := cutAt(line[len(parts[0]):], parts[5], true)
	replacement, flags := cutAt(rest, parts[5], false)
	for _, flag := range strings.TrimSpace(flags) {
		if !strings.ContainsRune("giIn", flag) {
			return "", fmt.Errorf("the flags of :s are g, i, I and n, not %c", flag)
		}
	}
	expression, breaks, err := b.expression(pattern, flags)
	if err != nil {
		return "", err
	}
	pieces, err := replacementParts(replacement)
	if err != nil {
		return "", err
	}

	text, before := string(b.Text), 0
	for range first {
		before += strings.IndexByte(text[before:], '\n') + 1
	}
	rest = text[before:]
	searched := rest
	if !breaks {
		searched = firstLines(rest, last-first+1)
	}
	matches, lines := matchesOn(searched, last-first, expression, strings.Contains(flags, "g"))
	if len(matches) == 0 {
		return "", errors.New("not found: " + pattern)
	}
	on := " on " + amount(lines, "line", "lines")
	if strings.Contains(flags, "n") {
		return amount(len(matches), "match", "matches") + on, nil
	}

	var out strings.Builder
	out.WriteString(text[:before])
	done := 0
	for _, match := range matches {
		out.WriteString(rest[done:match[0]])
		for _, piece := range pieces {
			out.WriteString(piece.text)
			if i := 2 * piece.group; i >= 0 && i < len(match) && match[i] >= 0 {
				out.WriteString(rest[match[i]:match[i+1]])
			}
		}
		done = match[1]
	}
	b.save()
	b.Text = []rune(out.String() + rest[done:])
	b.Pos = b.firstWord(utf8.RuneCountInString(out.String()))
	return amount(len(matches), "change", "changes") + on, nil
}

// matchesOn finds what a substitution replaces from the start of a text up to a line, counted from zero, and on how
// many lines. without all it is the first match of each line. an empty one at the end of a line is only taken alone.
func matchesOn(text string, last int, expression *regexp.Regexp, all bool) (matches [][]int, lines int) {
	line, taken, seen := 0, -1, 0
	for _, match := range expression.FindAllStringSubmatchIndex(text, -1) {
		from, to := match[0], match[1]
		line += strings.Count(text[seen:from], "\n")
		if seen = from; line > last {
			break
		}
		empty := from == to && (from == len(text) || text[from] == '\n')
		if line == taken && (empty || !all) {
			continue
		}
		if line != taken {
			lines, taken = lines+1, line
		}
		matches = append(matches, match)
	}
	return matches, lines
}

// firstLines are the first n lines of a text, without the line break after them.
func firstLines(text string, n int) string {
	end := -1
	for range n {
		next := strings.IndexByte(text[end+1:], '\n')
		if next < 0 {
			return text
		}
		end += 1 + next
	}
	return text[:end]
}

// amount is a number with its noun.
func amount(n int, one, more string) string {
	if n != 1 {
		one = more
	}
	return strconv.Itoa(n) + " " + one
}

// lineRange are the first and the last line, counted from zero, that the range before s names.
func (b *Buffer) lineRange(parts []string) (int, int, error) {
	total := strings.Count(string(b.Text), "\n")
	if parts[1] != "" {
		return 0, total, nil
	}
	on := func(p int) int { return strings.Count(string(b.Text[:p]), "\n") }
	line := func(address string) (int, error) {
		at := on(b.Pos)
		for _, part := range addressParts.FindAllString(address, -1) {
			switch part[0] {
			case '.':
			case '$':
				at = total
			case '\'':
				if !strings.HasPrefix(b.Mode, "visual") {
					return 0, errors.New("nothing is selected")
				}
				if at = on(min(b.Anchor, b.Pos)); part == "'>" {
					at = on(max(b.Anchor, b.Pos))
				}
			case '+', '-':
				by := 1
				if len(part) > 1 {
					by, _ = strconv.Atoi(part[1:])
				}
				if part[0] == '-' {
					by = -by
				}
				at += by
			default:
				n, _ := strconv.Atoi(part)
				at = max(0, n-1)
			}
		}
		if at < 0 || at > total {
			return 0, errors.New("there is no line " + address)
		}
		return at, nil
	}

	first, err := line(parts[2])
	last := first
	if err == nil && parts[3] != "" {
		last, err = line(parts[4])
	}
	return min(first, last), max(first, last), err
}

// cutAt splits a text at the first delimiter that has no backslash before it, and in a pattern is not in brackets.
func cutAt(text, delimiter string, pattern bool) (string, string) {
	var out strings.Builder
	for i := 0; i < len(text); {
		rest := text[i:]
		if strings.HasPrefix(rest, delimiter) {
			return out.String(), rest[len(delimiter):]
		}
		if strings.HasPrefix(rest, `\`+delimiter) {
			out.WriteString(delimiter)
			i += 1 + len(delimiter)
			continue
		}

		n := 1
		if rest[0] == '\\' && len(rest) > 1 {
			_, n = utf8.DecodeRuneInString(rest[1:])
			n++
		} else if pattern && rest[0] == '[' {
			n = max(1, bracketEnd(rest))
		}
		out.WriteString(rest[:n])
		i += n
	}
	return out.String(), ""
}

// bracketEnd is the length of a set such as [^]a-z] at the start of a pattern, or nothing when it is not closed.
func bracketEnd(pattern string) int {
	i := 1
	if strings.HasPrefix(pattern[i:], "^") {
		i++
	}
	if strings.HasPrefix(pattern[i:], "]") {
		i++
	}
	for ; i < len(pattern); i++ {
		switch class := strings.Index(pattern[i:], ":]"); {
		case strings.HasPrefix(pattern[i:], "[:") && class > 0:
			i += class + 1
		case pattern[i] == '\\':
			i++
		case pattern[i] == ']':
			return i + 1
		}
	}
	return 0
}

// escapes are what a backslash and a letter of a vim pattern are in a go one.
var escapes = map[string]string{
	"(": "(", ")": ")", "|": "|", "+": "+", "=": "?", "?": "?", "<": string(wordStart), ">": string(wordEnd), "n": `\n`, "t": `\t`,
	"s": `[ \t]`, "S": `[^ \t\n]`, "d": `[0-9]`, "D": `[^0-9\n]`, "w": `[0-9A-Za-z_]`, "W": `[^0-9A-Za-z_\n]`,
	"a": `[A-Za-z]`, "A": `[^A-Za-z\n]`, "l": `[a-z]`, "L": `[^a-z\n]`, "u": `[A-Z]`, "U": `[^A-Z\n]`,
	"x": `[0-9A-Fa-f]`, "X": `[^0-9A-Fa-f\n]`,
}

// expression compiles a pattern of vim, one of go after \v, or the last search when there is none. case matters unless
// the flags or the pattern say otherwise. it also tells whether the pattern can take a line break.
func (b *Buffer) expression(pattern, flags string) (*regexp.Regexp, bool, error) {
	fold := strings.LastIndexByte(flags, 'i') > strings.LastIndexByte(flags, 'I')
	source := ""
	switch {
	case pattern == "" && b.Search == "":
		return nil, false, errors.New("there is no last search")
	case pattern == "":
		last := NewPattern(b.Search)
		if source, fold = regexp.QuoteMeta(string(last.text)), true; last.word {
			source = `\b` + source + `\b`
		}
	case strings.HasPrefix(pattern, `\v`):
		source = pattern[2:]
	default:
		for _, letter := range []string{`\c`, `\C`} {
			if strings.Contains(strings.ReplaceAll(pattern, `\\`, ""), letter) {
				fold, pattern = letter == `\c`, strings.ReplaceAll(pattern, letter, "")
			}
		}
		var err error
		if source, err = translate(pattern); err != nil {
			return nil, false, err
		}
	}

	source, breaks, err := checkPattern("(?m:"+source+")", pattern)
	if err != nil {
		return nil, false, err
	}
	if fold {
		source = "(?i)" + source
	}
	compiled, err := regexp.Compile(source)
	if err != nil {
		return nil, false, errors.New("the pattern is not valid: " + pattern)
	}
	return compiled, breaks, nil
}

// translate writes a pattern of vim as go reads it.
func translate(pattern string) (string, error) {
	var out strings.Builder
	begins, starts := true, false
	for i := 0; i < len(pattern); {
		rest := pattern[i:]
		began, started := begins, starts
		begins, starts = false, strings.HasPrefix(rest, `\<`)
		r, n := utf8.DecodeRuneInString(rest)
		ends := func(rest string) bool {
			return rest == "" || strings.HasPrefix(rest, `\|`) || strings.HasPrefix(rest, `\)`) || strings.HasPrefix(rest, `\n`)
		}
		switch {
		case strings.HasPrefix(rest, `\%(`):
			out.WriteString("(?:")
			n, begins = 3, true
		case strings.HasPrefix(rest, `\{`):
			end := strings.IndexByte(rest, '}')
			if end < 0 {
				return "", errors.New(`\{ has no }`)
			}
			out.WriteString(repetition(strings.TrimSuffix(rest[2:end], `\`)))
			n = end + 1
		case r == '\\' && len(rest) > 1:
			letter, size := utf8.DecodeRuneInString(rest[1:])
			n = 1 + size
			known, found := escapes[string(letter)]
			if !found && (unicode.IsLetter(letter) || unicode.IsDigit(letter) || strings.ContainsRune("@&%_", letter)) {
				return "", fmt.Errorf(`\%c is not supported in a pattern`, letter)
			}
			if !found {
				known = regexp.QuoteMeta(string(letter))
			}
			out.WriteString(known)
			begins = letter == '(' || letter == '|' || letter == 'n'
		case r == '[' && bracketEnd(rest) > 0:
			// a set takes no line break, also one of what is not wanted
			n = bracketEnd(rest)
			out.WriteString(strings.ReplaceAll(rest[:n-1], "[:space:]", `\t `))
			if rest[1] == '^' {
				out.WriteString(`\n`)
			}
			out.WriteByte(']')
		case r == '.' && (started && !quantified(rest[1:]) || strings.HasPrefix(rest[1:], `\>`)):
			out.WriteString(escapes["w"])
		case r == '*' && !began || r == '.' || r == '^' && began || r == '$' && ends(rest[1:]):
			out.WriteRune(r)
			begins = r == '^'
		default:
			out.WriteString(regexp.QuoteMeta(string(r)))
		}
		i += n
	}
	return out.String(), nil
}

// quantified reports whether a pattern goes on with how often what is before it may come.
func quantified(rest string) bool {
	return slices.ContainsFunc([]string{"*", `\+`, `\=`, `\?`, `\{`}, func(mark string) bool { return strings.HasPrefix(rest, mark) })
}

// repetition is \{n,m} as go writes it.
func repetition(times string) string {
	times, few := strings.CutPrefix(times, "-")
	from, to, both := strings.Cut(times, ",")
	out := "{" + times + "}"
	if from == "" && to == "" {
		out = "*"
	} else if both && from == "" {
		out = "{0," + to + "}"
	}
	if few {
		out += "?"
	}
	return out
}

// written is a piece of a replacement: a text and then what a group matched, or no group when it is negative.
type written struct {
	text  string
	group int
}

// replacementParts reads what is to be written: & and \0 are the match, \1 to \9 its groups and \r a line break.
func replacementParts(replacement string) ([]written, error) {
	var parts []written
	var text strings.Builder
	group := func(n int) {
		parts = append(parts, written{text.String(), n})
		text.Reset()
	}
	for i := 0; i < len(replacement); i++ {
		c := replacement[i]
		if c == '&' {
			group(0)
			continue
		}
		if c != '\\' || i == len(replacement)-1 {
			text.WriteByte(c)
			continue
		}

		i++
		switch c = replacement[i]; {
		case c >= '0' && c <= '9':
			group(int(c - '0'))
		case c == 'r' || c == 'n':
			text.WriteByte('\n')
		case c == 't':
			text.WriteByte('\t')
		case c == '=' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z':
			return nil, fmt.Errorf(`\%c is not supported in a replacement`, c)
		default:
			text.WriteByte(c)
		}
	}
	group(-1)
	return parts, nil
}
