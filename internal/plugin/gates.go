package plugin

import (
	"cmp"
	"regexp"
	"slices"

	lua "github.com/yuin/gopher-lua"
)

// AskedDefinition is a callback that is asked in its turn: a gate, which decides on every call of the assistant before
// it runs, or one that may add something to every request before it is sent. a gate is attended when it puts calls to
// the user, who follows the turn then, and shares when a command the user runs by hand is for the assistant as well.
type AskedDefinition struct {
	Kind, Name, Callback, Owner, Lease string
	Priority                           int
	Revision                           uint64
	Attended, Shares                   bool
}

// maxAsked bounds how many are asked one question.
const maxAsked = 32

var gateName = regexp.MustCompile(`^[a-z][a-z0-9_.-]{0,63}$`)

// installGates registers callbacks that are asked by priority, then as registered.
func (e *engine) installGates(api *lua.LTable) {
	api.RawSetString("gates", e.L.SetFuncs(e.L.NewTable(), map[string]lua.LGFunction{
		"add": e.addAsked("gate", &e.manifest.Gates), "remove": e.removeAsked("gate", &e.manifest.Gates),
	}))
	api.RawSetString("requests", e.L.SetFuncs(e.L.NewTable(), map[string]lua.LGFunction{
		"before": e.addAsked("request", &e.manifest.Requests), "remove": e.removeAsked("request", &e.manifest.Requests),
	}))
}

// addAsked registers a callback of one kind under a name no other package uses.
func (e *engine) addAsked(kind string, all *[]AskedDefinition) lua.LGFunction {
	return func(L *lua.LState) int {
		e.registration(L)
		definition := AskedDefinition{Kind: kind, Name: L.CheckString(1), Owner: e.owner, Lease: e.surfaceLease()}
		if !gateName.MatchString(definition.Name) {
			L.RaiseError("invalid %s name: %s", kind, definition.Name)
		}
		if options := L.OptTable(3, nil); options != nil {
			var decoded struct {
				Priority int  `json:"priority"`
				Attended bool `json:"attended"`
				Shares   bool `json:"shares"`
			}
			decodeTypedValue(L, options, &decoded)
			definition.Priority, definition.Attended, definition.Shares = decoded.Priority, decoded.Attended, decoded.Shares
			if (decoded.Attended || decoded.Shares) && kind != "gate" {
				L.RaiseError("attended and shares are only for a gate")
			}
		}
		if definition.Priority < -10000 || definition.Priority > 10000 {
			L.RaiseError("invalid %s priority", kind)
		}
		if slices.ContainsFunc(*all, func(other AskedDefinition) bool { return other.Name == definition.Name }) {
			L.RaiseError("a %s named %s exists", kind, definition.Name)
		}
		if len(*all) >= maxAsked {
			L.RaiseError("%ss exceed %d", kind, maxAsked)
		}
		definition.Callback = e.callback(L, L.Get(2))
		definition.Revision = e.serial
		*all = append(*all, definition)
		slices.SortStableFunc(*all, func(a, b AskedDefinition) int { return cmp.Compare(a.Priority, b.Priority) })
		return 0
	}
}

// removeAsked takes a callback of the calling package away.
func (e *engine) removeAsked(kind string, all *[]AskedDefinition) lua.LGFunction {
	return func(L *lua.LState) int {
		e.registration(L)
		name := L.CheckString(1)
		*all = slices.DeleteFunc(*all, func(definition AskedDefinition) bool {
			if definition.Name == name && definition.Owner != e.owner {
				L.RaiseError("the %s belongs to another package", kind)
			}
			return definition.Name == name
		})
		return 0
	}
}

// asked lists the callbacks of every kind.
func (m Manifest) asked() []AskedDefinition { return slices.Concat(m.Gates, m.Requests) }

// Gates returns the gates of the accepted configuration in the order they are asked.
func (r *Runtime) Gates() []AskedDefinition {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.manifest.Gates)
}

// Requests returns who is asked before a request, in order.
func (r *Runtime) Requests() []AskedDefinition {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.manifest.Requests)
}

// Binding is what a question to the callback is bound to.
func (d AskedDefinition) Binding() InvocationBinding {
	return InvocationBinding{d.Kind, d.Name, "ask", d.Owner, d.Lease, d.Callback, d.Revision}
}
