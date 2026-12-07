package plugin

import (
	"unicode/utf8"

	lua "github.com/yuin/gopher-lua"
)

// installEventMatcher exposes bounded glob matching without reading workspace state.
func (e *engine) installEventMatcher(api *lua.LTable) {
	events := api.RawGetString("events").(*lua.LTable)
	events.RawSetString("matches", e.L.NewFunction(func(L *lua.LState) int {
		pattern, ok := L.Get(1).(lua.LString)
		if !ok {
			L.RaiseError("events.matches requires a string pattern")
		}
		compiled, err := compileEventGlob(string(pattern))
		if err != nil {
			L.RaiseError("events.matches: %v", err)
		}

		subject := eventMatch(L, L.Get(2))
		L.Push(lua.LBool(subject != nil && compiled.MatchString(*subject)))
		return 1
	}))
}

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
