package modeltool

import (
	"errors"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

type DraftString struct {
	Text     string
	Complete bool
}

// decodeDraftString retains completed runes; complete means the closing quote arrived.
func decodeDraftString(raw string) (DraftString, int, error) {
	if len(raw) == 0 || raw[0] != '"' {
		return DraftString{}, 0, errors.New("expected a json string")
	}
	var out strings.Builder
	i := 1
	for i < len(raw) {
		switch raw[i] {
		case '"':
			return DraftString{Text: out.String(), Complete: true}, i + 1, nil
		case '\\':
			if i+1 == len(raw) {
				return DraftString{Text: out.String()}, len(raw), nil
			}
			switch raw[i+1] {
			case '"', '\\', '/':
				out.WriteByte(raw[i+1])
			case 'b', 'f', 'n', 'r', 't':
				out.WriteByte("\b\f\n\r\t"[strings.IndexByte("bfnrt", raw[i+1])])
			case 'u':
				value, used, err := draftUnicode(raw[i+2:], false)
				if err != nil {
					return DraftString{}, 0, err
				}
				if used == 0 {
					return DraftString{Text: out.String()}, len(raw), nil
				}
				out.WriteRune(value)
				i += used
			default:
				return DraftString{}, 0, errors.New("invalid json escape")
			}
			i += 2
		default:
			if raw[i] < 0x20 {
				return DraftString{}, 0, errors.New("invalid json control byte")
			}
			if !utf8.FullRuneInString(raw[i:]) {
				return DraftString{Text: out.String()}, len(raw), nil
			}
			value, used := utf8.DecodeRuneInString(raw[i:])
			if value == utf8.RuneError && used == 1 {
				return DraftString{}, 0, errors.New("invalid json utf-8")
			}
			out.WriteRune(value)
			i += used
		}
	}
	return DraftString{Text: out.String()}, i, nil
}

// draftUnicode returns zero bytes for an unfinished escape; low requires a surrogate's second half.
func draftUnicode(raw string, low bool) (rune, int, error) {
	n := min(4, len(raw))
	for i := 0; i < n; i++ {
		if !strings.ContainsRune("0123456789abcdefABCDEF", rune(raw[i])) {
			return 0, 0, errors.New("invalid json unicode escape")
		}
	}
	if n == 0 {
		return 0, 0, nil
	}
	value, err := strconv.ParseUint(raw[:n], 16, 16)
	if err != nil {
		return 0, 0, err
	}
	minimum := value << (4 * (4 - n))
	maximum := minimum + (1 << (4 * (4 - n))) - 1
	if low && (maximum < 0xdc00 || minimum > 0xdfff) || !low && minimum >= 0xdc00 && maximum <= 0xdfff {
		return 0, 0, errors.New("json contains an unpaired unicode surrogate")
	}
	if n < 4 {
		return 0, 0, nil
	}
	if value < 0xd800 || value > 0xdbff {
		return rune(value), 4, nil
	}
	suffix := raw[4:]
	for i := 0; i < min(2, len(suffix)); i++ {
		if suffix[i] != "\\u"[i] {
			return 0, 0, errors.New("json contains an unpaired unicode surrogate")
		}
	}
	if len(suffix) < 2 {
		return 0, 0, nil
	}
	second, used, err := draftUnicode(suffix[2:], true)
	if err != nil || used == 0 {
		return 0, 0, err
	}
	return utf16.DecodeRune(rune(value), second), 6 + used, nil
}
