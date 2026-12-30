package plugin

import (
	"github.com/erdajt/wraith/internal/variables"
	lua "github.com/yuin/gopher-lua"
)

// installStandins lets a package keep texts from every provider. a hidden text is hidden before the call returns, so a
// package hides first and uses it then.
func (e *engine) installStandins(api *lua.LTable) {
	api.RawSetString("standins", e.L.SetFuncs(e.L.NewTable(), map[string]lua.LGFunction{
		"hide": func(L *lua.LState) int {
			var values []struct {
				Name string `json:"name"`
				Text string `json:"text"`
			}
			decodeTypedValue(L, L.CheckTable(1), &values)
			entries := make([]variables.Entry, len(values))
			for i, value := range values {
				entries[i] = variables.Entry{Name: value.Name, Value: value.Text}
			}
			if err := e.hidden.Add(entries); err != nil {
				L.RaiseError("%s", err)
			}
			return 0
		},
	}))
}

// Hidden is what the packages of this runtime keep from every provider.
func (r *Runtime) Hidden() *variables.Hidden { return r.hidden }
