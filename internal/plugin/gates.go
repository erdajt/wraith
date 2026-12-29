package plugin

import (
	"cmp"
	"regexp"
	"slices"

	lua "github.com/yuin/gopher-lua"
)

// GateDefinition is a callback that decides on every call of the assistant before it runs.
type GateDefinition struct {
	Name, Callback, Owner, Lease string
	Priority                     int
	Revision                     uint64
}

// maxGates bounds how many decide on one call.
const maxGates = 32

var gateName = regexp.MustCompile(`^[a-z][a-z0-9_.-]{0,63}$`)

// installGates registers callbacks that are asked about a call one after the other: by priority, then as registered.
func (e *engine) installGates(api *lua.LTable) {
	api.RawSetString("gates", e.L.SetFuncs(e.L.NewTable(), map[string]lua.LGFunction{
		"add": func(L *lua.LState) int {
			e.registration(L)
			definition := GateDefinition{Name: L.CheckString(1), Owner: e.owner, Lease: e.surfaceLease()}
			if !gateName.MatchString(definition.Name) {
				L.RaiseError("invalid gate name: %s", definition.Name)
			}
			if options := L.OptTable(3, nil); options != nil {
				var decoded struct {
					Priority int `json:"priority"`
				}
				decodeTypedValue(L, options, &decoded)
				definition.Priority = decoded.Priority
			}
			if definition.Priority < -10000 || definition.Priority > 10000 {
				L.RaiseError("invalid gate priority")
			}
			if slices.ContainsFunc(e.manifest.Gates, func(g GateDefinition) bool { return g.Name == definition.Name }) {
				L.RaiseError("a gate named %s exists", definition.Name)
			}
			if len(e.manifest.Gates) >= maxGates {
				L.RaiseError("gates exceed %d", maxGates)
			}
			definition.Callback = e.callback(L, L.Get(2))
			definition.Revision = e.serial
			e.manifest.Gates = append(e.manifest.Gates, definition)
			slices.SortStableFunc(e.manifest.Gates, func(a, b GateDefinition) int { return cmp.Compare(a.Priority, b.Priority) })
			return 0
		},
		"remove": func(L *lua.LState) int {
			e.registration(L)
			name := L.CheckString(1)
			e.manifest.Gates = slices.DeleteFunc(e.manifest.Gates, func(g GateDefinition) bool {
				if g.Name == name && g.Owner != e.owner {
					L.RaiseError("the gate belongs to another package")
				}
				return g.Name == name
			})
			return 0
		},
	}))
}

// Gates returns the gates of the accepted configuration in the order they are asked.
func (r *Runtime) Gates() []GateDefinition {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.manifest.Gates)
}

// Binding is what a call to the gate is bound to.
func (g GateDefinition) Binding() InvocationBinding {
	return InvocationBinding{"gate", g.Name, "decide", g.Owner, g.Lease, g.Callback, g.Revision}
}
