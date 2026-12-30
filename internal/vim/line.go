package vim

import (
	"strings"
	"unicode"
)

// Line applies one key to what is typed after : or /, and reports whether the key leaves it.
func Line(line, key, text string) (string, bool) {
	switch key {
	case "esc":
		return "", true
	case "backspace":
		if line == "" {
			return "", true
		}
		runes := []rune(line)
		return string(runes[:len(runes)-1]), false
	case "ctrl+u":
		return "", false
	case "ctrl+w":
		line = strings.TrimRightFunc(line, unicode.IsSpace)
		return line[:strings.LastIndexFunc(line, unicode.IsSpace)+1], false
	}
	return line + text, false
}
