package config

import "strconv"

// rgb reads a #rrggbb color.
func rgb(c string) (uint64, bool) {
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
	value, ok := rgb(c)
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
