package plugin

import (
	"github.com/erdajt/wraith/internal/variables"
	lua "github.com/yuin/gopher-lua"
)

// StandinProvider is the callback that says which private values a conversation has.
type StandinProvider struct {
	Callback, Owner, Lease string
	Revision               uint64
}

// Binding is what a question to the provider is bound to.
func (p StandinProvider) Binding() InvocationBinding {
	return InvocationBinding{"standins", "values", "provide", p.Owner, p.Lease, p.Callback, p.Revision}
}

// installStandins lets a package keep texts from every provider. a hidden text is hidden before the call returns, so a
// package hides first and uses it then.
func (e *engine) installStandins(api *lua.LTable) {
	api.RawSetString("standins", e.L.SetFuncs(e.L.NewTable(), map[string]lua.LGFunction{
		"provide": func(L *lua.LState) int {
			e.registration(L)
			if e.manifest.Standins != nil && e.manifest.Standins.Owner != e.owner {
				L.RaiseError("another package provides the private values")
			}
			e.manifest.Standins = &StandinProvider{Callback: e.callback(L, L.Get(1)), Owner: e.owner, Lease: e.surfaceLease(), Revision: e.serial}
			return 0
		},
		"refresh": func(L *lua.LState) int {
			if !e.setup {
				e.emit(L, Effect{Name: "standins.refresh"})
			}
			return 0
		},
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
		"redact": func(L *lua.LState) int {
			L.Push(lua.LString(e.private().Redact(L.CheckString(1))))
			return 1
		},
	}))
}

// private hides values under the names the conversation knows them by whose call runs. another one may have given the
// same value another name.
func (e *engine) private() variables.Snapshot {
	if values := e.invocations.valuesOf(e.invocationID); values != nil {
		return *values
	}
	return variables.Unknown(e.hidden)
}

// Hidden is what the packages of this runtime keep from every provider.
func (r *Runtime) Hidden() *variables.Hidden { return r.hidden }
