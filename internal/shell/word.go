package shell

import (
	"errors"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// decoder takes the quotes off a word. it stops being exact where the shell would put something else in place of what is
// written.
type decoder struct {
	text                   strings.Builder
	exact                  bool
	bracket, brace, choice bool
}

// parts decodes the parts of a word and reports whether nothing is run, computed or multiplied to get it.
func (d *decoder) parts(parts []syntax.WordPart, quoted bool) bool {
	for _, part := range parts {
		switch part := part.(type) {
		case *syntax.Lit:
			if quoted {
				d.quoted(part.Value)
			} else if !d.bare(part.Value) {
				return false
			}
		case *syntax.SglQuoted:
			if part.Dollar {
				return false
			}
			d.text.WriteString(part.Value)
		case *syntax.DblQuoted:
			if part.Dollar || !d.parts(part.Parts, true) {
				return false
			}
		case *syntax.ParamExp:
			if !plain(part) {
				return false
			}
			d.exact = false
			d.text.WriteString("$" + part.Param.Value)
		default:
			return false
		}
	}
	return true
}

// quoted takes the escapes out of text between double quotes.
func (d *decoder) quoted(text string) {
	for i := 0; i < len(text); i++ {
		if text[i] == '\\' && i+1 < len(text) && strings.IndexByte("$`\"\\\n", text[i+1]) >= 0 {
			if i++; text[i] == '\n' {
				continue
			}
		}
		d.text.WriteByte(text[i])
	}
}

// bare takes the escapes out of text without quotes. it fails for braces with a choice in them, which make several
// words: a comma or a range after any opening brace counts, wherever the brace closes. a backslash that ends the source
// escapes nothing, and shells differ in what they make of it.
func (d *decoder) bare(text string) bool {
	for i := 0; i < len(text); i++ {
		switch text[i] {
		case '\\':
			if i++; i == len(text) {
				return false
			}
			if text[i] == '\n' {
				continue
			}
		case '*', '?':
			d.exact = false
		case '[':
			d.bracket = true
		case ']':
			d.exact = d.exact && !d.bracket
		case '{':
			d.brace = true
		case ',':
			d.choice = d.choice || d.brace
		case '.':
			d.choice = d.choice || d.brace && i+1 < len(text) && text[i+1] == '.'
		case '}':
			if d.choice {
				return false
			}
		case '~':
			if before := d.text.String(); before == "" || strings.HasSuffix(before, ":") || strings.HasSuffix(before, "=") {
				d.exact = false
			}
		}
		d.text.WriteByte(text[i])
	}
	return true
}

// plain reports whether a parameter is no more than $NAME or ${NAME}.
func plain(p *syntax.ParamExp) bool {
	return p.Param != nil && !p.Excl && !p.Length && !p.Width && p.Index == nil && p.Slice == nil && p.Repl == nil && p.Exp == nil && p.Names == 0
}

// Quote writes text as one word that sh, bash and zsh read back as it is. digits are quoted because a shell takes them
// for a file descriptor before a redirect.
func Quote(text string) (string, error) {
	if strings.ContainsRune(text, 0) {
		return "", errors.New("a null byte cannot be written in a shell word")
	}
	bare := strings.Trim(text, "0123456789") != "" && !syntax.IsKeyword(text)
	for _, c := range text {
		bare = bare && (c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("_@%+:,./-", c))
	}
	if bare {
		return text, nil
	}
	return "'" + strings.ReplaceAll(text, "'", `'\''`) + "'", nil
}
