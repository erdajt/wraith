package jsontext

import (
	"errors"
	"strconv"
	"unicode/utf8"
)

// CheckStrings rejects invalid unicode before encoding/json replaces it; syntax is checked by the caller.
func CheckStrings(raw []byte) error {
	if !utf8.Valid(raw) {
		return errors.New("json contains invalid utf-8")
	}

	quoted := false
	for i := 0; i < len(raw); i++ {
		if raw[i] == '"' {
			quoted = !quoted
			continue
		}
		if !quoted || raw[i] != '\\' {
			continue
		}
		i++
		if i >= len(raw) || raw[i] != 'u' {
			continue
		}
		if i+4 >= len(raw) {
			return errors.New("invalid json unicode escape")
		}
		value, err := strconv.ParseUint(string(raw[i+1:i+5]), 16, 16)
		if err != nil {
			return errors.New("invalid json unicode escape")
		}
		i += 4
		if value >= 0xdc00 && value <= 0xdfff {
			return errors.New("json contains an unpaired unicode surrogate")
		}
		if value < 0xd800 || value > 0xdbff {
			continue
		}
		if i+6 >= len(raw) || raw[i+1] != '\\' || raw[i+2] != 'u' {
			return errors.New("json contains an unpaired unicode surrogate")
		}
		low, err := strconv.ParseUint(string(raw[i+3:i+7]), 16, 16)
		if err != nil || low < 0xdc00 || low > 0xdfff {
			return errors.New("json contains an unpaired unicode surrogate")
		}
		i += 6
	}
	return nil
}
