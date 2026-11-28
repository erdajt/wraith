package plugin

import (
	"unicode/utf8"

	lua "github.com/yuin/gopher-lua"
)

// eventMatch validates optional match metadata without converting payload values.
func eventMatch(L *lua.LState, value lua.LValue) *string {
	if value == lua.LNil {
		return nil
	}
	text, ok := value.(lua.LString)
	if !ok {
		L.RaiseError("event match must be a string")
	}
	match := string(text)
	if len(match) > 4096 || !utf8.ValidString(match) {
		L.RaiseError("event match requires valid utf-8 within 4096 bytes")
	}
	for _, character := range match {
		if character < 32 || character == 127 {
			L.RaiseError("event match cannot contain control characters")
		}
	}
	return &match
}
