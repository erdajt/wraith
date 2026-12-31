package config

import (
	"fmt"
	"strconv"
)

// defaultColor is what the terminal draws with when nothing else is said.
const defaultColor = "default"

// Faint is the terminal's own text drawn weaker, which reads on every background. only the palette of the terminal has
// it: it is no color, so what is drawn over it has to end it.
const Faint = "faint"

// ValidColor reports whether a color is #rrggbb, default or one of the terminal's own from 0 to 15.
func ValidColor(c string) bool {
	if c == defaultColor {
		return true
	}
	if _, ok := RGB(c); ok {
		return true
	}
	_, ok := numbered(c)
	return ok
}

// numbered reads a color of the terminal's own.
func numbered(c string) (int, bool) {
	switch {
	case len(c) == 1 && c[0] >= '0' && c[0] <= '9':
		return int(c[0] - '0'), true
	case len(c) == 2 && c[0] == '1' && c[1] >= '0' && c[1] <= '5':
		return 10 + int(c[1]-'0'), true
	}
	return 0, false
}

// RGB reads a #rrggbb color. what the other colors look like only the terminal knows.
func RGB(c string) (uint64, bool) {
	if len(c) != 7 || c[0] != '#' {
		return 0, false
	}
	for _, r := range []byte(c[1:]) {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f' || r >= 'A' && r <= 'F') {
			return 0, false
		}
	}
	value, err := strconv.ParseUint(c[1:], 16, 32)
	return value, err == nil
}

// ColorCode writes a color as the parameter of a terminal escape sequence, or nothing where there is none.
func ColorCode(c string, background bool) string {
	base := 30
	if background {
		base = 40
	}
	switch {
	case c == defaultColor:
		return strconv.Itoa(base + 9)
	case c == Faint && background:
		return "100"
	case c == Faint:
		return "39;2"
	}
	if number, ok := numbered(c); ok && number > 7 {
		return strconv.Itoa(base + 60 + number - 8)
	} else if ok {
		return strconv.Itoa(base + number)
	}

	value, ok := RGB(c)
	if !ok {
		return ""
	}
	code := append(make([]byte, 0, 16), "38;2;"...)
	if background {
		code[0] = '4'
	}
	code = strconv.AppendUint(code, value>>16, 10)
	code = strconv.AppendUint(append(code, ';'), value>>8&255, 10)
	return string(strconv.AppendUint(append(code, ';'), value&255, 10))
}

// Mix lays a share of one color over another, or gives nothing when only the terminal knows one of them.
func Mix(under, over string, share, of uint64) string {
	below, known := RGB(under)
	above, ok := RGB(over)
	if !known || !ok {
		return ""
	}
	var mixed uint64
	for shift := 0; shift < 24; shift += 8 {
		mixed |= ((below>>shift&255)*(of-share) + (above>>shift&255)*share) / of << shift
	}
	return fmt.Sprintf("#%06x", mixed)
}
