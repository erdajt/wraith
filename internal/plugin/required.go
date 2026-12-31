package plugin

import (
	"cmp"
	"slices"
	"strings"

	lua "github.com/yuin/gopher-lua"
)

// requirement is a package nothing is sent without. problem says why it could not be loaded, disabled that the user
// turned it off by name.
type requirement struct {
	Name       string `json:"name"`
	Plugin     string `json:"plugin"`
	Problem    string `json:"problem"`
	Installing bool   `json:"installing"`
	Disabled   bool   `json:"disabled"`
}

// declaration is the list of a package manager, and whether it still loads packages, required ones or others. it goes
// with the package that made it.
type declaration struct {
	owner    string
	packages []requirement
	starting bool
}

const maxRequired = 128

// installRequired lets the package manager say what has to be loaded before anything is sent.
func (e *engine) installRequired(plugins *lua.LTable) {
	plugins.RawSetString("required", e.L.NewFunction(func(L *lua.LState) int {
		e.registration(L)
		if e.required != nil && e.required.owner != e.owner {
			L.RaiseError("another package says which packages are required")
		}
		var list []requirement
		decodeTypedValue(L, L.CheckTable(1), &list)
		if len(list) > maxRequired {
			L.RaiseError("required packages exceed %d", maxRequired)
		}
		var options struct {
			Starting bool `json:"starting"`
		}
		if given := L.OptTable(2, nil); given != nil {
			decodeTypedValue(L, given, &options)
		}
		for i, r := range list {
			if r.Name == "" || len(r.Name) > 128 || slices.ContainsFunc(list[:i], func(other requirement) bool { return other.Name == r.Name }) {
				L.RaiseError("a required package needs a name of its own of at most 128 bytes")
			}
			if r.Disabled && (r.Installing || r.Plugin+r.Problem != "") {
				L.RaiseError("%s is disabled, so nothing else can be said of it", r.Name)
			}
			list[i].Problem, _, _ = strings.Cut(r.Problem, "\n")
		}
		e.required = &declaration{e.owner, list, options.Starting}
		return 0
	}))
}

// judgeReady writes into the manifest why nothing may be sent with what is registered now, and whether that is only
// because a package is still being installed.
func (e *engine) judgeReady() {
	e.manifest.Unready, e.manifest.Installing = "", false
	e.manifest.Starting = e.required != nil && e.required.starting
	if e.required == nil {
		e.manifest.Unready = e.undeclared
		return
	}
	for _, r := range e.release {
		if e.declared(r.Name) == nil {
			e.manifest.Unready = r.Name + " is required and was left out"
			if r.Problem != "" {
				e.manifest.Unready = r.Name + " did not load: " + r.Problem
			}
			return
		}
	}
	waits := ""
	for _, r := range e.required.packages {
		switch {
		case r.Disabled || e.running(r.Plugin):
			continue
		case r.Problem != "":
			e.manifest.Unready = r.Name + " did not load: " + r.Problem
			return
		case r.Installing:
			waits = cmp.Or(waits, r.Name+" is still being installed")
		default:
			e.manifest.Unready = r.Name + " is not loaded"
			return
		}
	}
	for _, r := range e.release {
		known := e.declared(r.Name)
		for _, name := range r.Gates {
			if e.running(known.Plugin) && !slices.ContainsFunc(e.manifest.Gates, func(g AskedDefinition) bool { return g.Name == name && g.Owner == e.packages[known.Plugin].owner }) {
				e.manifest.Unready = r.Name + " did not register its " + name + " check"
				return
			}
		}
		if p := e.manifest.Standins; r.Standins && e.running(known.Plugin) && (p == nil || p.Owner != e.packages[known.Plugin].owner) {
			e.manifest.Unready = r.Name + " does not say what the private values are"
			return
		}
	}
	e.manifest.Unready, e.manifest.Installing = waits, waits != ""
}

// declared finds what the package manager says of a package.
func (e *engine) declared(name string) *requirement {
	i := slices.IndexFunc(e.required.packages, func(r requirement) bool { return r.Name == name })
	if i < 0 {
		return nil
	}
	return &e.required.packages[i]
}

// running reports whether a package is loaded and its setup is over.
func (e *engine) running(name string) bool {
	record, exists := e.packages[name]
	return exists && !record.loading && record.module != nil
}
