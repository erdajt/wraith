package plugin

import (
	"maps"
	"path/filepath"
	"slices"

	"github.com/erdajt/wraith/internal/config"
	lua "github.com/yuin/gopher-lua"
)

// ThemeChange is another theme, palettes that are registered, or both. a palette that is nil is taken away.
type ThemeChange struct {
	Theme    *string
	Save     bool
	Palettes map[string]*config.Palette
}

// Apply returns a configuration with the change in it.
func (t ThemeChange) Apply(c config.Config) config.Config {
	if t.Theme != nil {
		c.Theme = *t.Theme
	}
	if len(t.Palettes) > 0 {
		c.Themes = maps.Clone(c.Themes)
		if c.Themes == nil {
			c.Themes = map[string]config.Palette{}
		}
	}
	for name, p := range t.Palettes {
		if p == nil {
			delete(c.Themes, name)
		} else {
			c.Themes[name] = *p
		}
	}
	return c
}

// installThemes lets packages bring palettes and choose among them. only a choice made in init.lua stands over the one
// of config.yaml: a palette is there for the user to choose, and one of the user's own stays as they wrote it.
// the folder colors beside init.lua is looked through first.
func (e *engine) installThemes(api *lua.LTable, directory string) {
	written := e.manifest.Config.Themes
	if err := e.addThemes(filepath.Join(directory, "colors"), ""); err != nil {
		e.manifest.Diagnostics = append(e.manifest.Diagnostics, "themes: "+err.Error())
	}
	api.RawSetString("theme", e.L.SetFuncs(e.L.NewTable(), map[string]lua.LGFunction{
		"register": func(L *lua.LState) int {
			name := L.CheckString(1)
			if !themeName(name) {
				L.RaiseError("theme name requires 1-80 bytes")
			}
			var p config.Palette
			decodeTypedValue(L, L.CheckTable(2), &p)
			if err := p.Validate(name); err != nil {
				L.RaiseError("theme.register: %v", err)
			}
			if _, own := written[name]; !own || e.owner == "config" {
				e.putTheme(L, ThemeChange{Palettes: map[string]*config.Palette{name: &p}})
			}
			return 0
		},
		"use": func(L *lua.LState) int {
			name := L.CheckString(1)
			var options struct {
				Save bool `json:"save"`
			}
			if given := L.OptTable(2, nil); given != nil {
				decodeTypedValue(L, given, &options)
			}
			if e.setup && options.Save {
				L.RaiseError("a theme is saved from a callback, not while the configuration loads")
			}
			if e.setup {
				e.override("theme")
			}
			e.putTheme(L, ThemeChange{Theme: &name, Save: options.Save})
			return 0
		},
		"path": func(L *lua.LState) int {
			directory := L.CheckString(1)
			if !filepath.IsAbs(directory) {
				L.RaiseError("theme.path requires an absolute directory")
			}
			var options struct {
				From string `json:"from"`
			}
			if given := L.OptTable(2, nil); given != nil {
				decodeTypedValue(L, given, &options)
			}
			if options.From != "" && !themeName(options.From) {
				L.RaiseError("theme.path: from requires 1-80 bytes")
			}
			if err := e.addThemes(filepath.Clean(directory), options.From); err != nil {
				L.RaiseError("theme.path: %v", err)
			}
			return 0
		},
		"list": func(L *lua.LState) int {
			list := L.NewTable()
			add := func(name, from string) {
				row := L.NewTable()
				row.RawSetString("name", lua.LString(name))
				if from != "" {
					row.RawSetString("from", lua.LString(from))
				}
				list.Append(row)
			}
			seen := map[string]bool{}
			for _, name := range slices.Sorted(maps.Keys(e.manifest.Config.Themes)) {
				seen[name] = true
				add(name, "")
			}
			for _, file := range e.manifest.Themes {
				if !seen[file.Name] {
					seen[file.Name] = true
					add(file.Name, file.From)
				}
			}
			L.Push(list)
			return 1
		},
		"get": func(L *lua.LState) int {
			name := L.CheckString(1)
			p, there := e.manifest.Config.Themes[name]
			if !there {
				file, found := e.manifest.ThemeFile(name)
				if !found {
					L.Push(lua.LNil)
					return 1
				}
				var err error
				if p, err = e.readTheme(file); err != nil {
					L.Push(lua.LNil)
					L.Push(lua.LString(err.Error()))
					return 2
				}
			}
			return pushSurface(L, p)
		},
	}))
}

// putTheme changes what is drawn at once. nothing of the workspace depends on it, so nothing has to be waited for.
func (e *engine) putTheme(L *lua.LState, change ThemeChange) {
	if !e.setup {
		e.emit(L, Effect{Name: "theme.change", Data: change})
	}
	e.manifest.Config = change.Apply(e.manifest.Config)
}

// themeChange finds what another configuration has of the theme.
func themeChange(c, next config.Config) (change ThemeChange, changed bool) {
	if next.Theme != c.Theme {
		change.Theme = &next.Theme
	}
	change.Palettes = map[string]*config.Palette{}
	for name, p := range next.Themes {
		if old, there := c.Themes[name]; !there || old != p {
			change.Palettes[name] = &p
		}
	}
	for name := range c.Themes {
		if _, there := next.Themes[name]; !there {
			change.Palettes[name] = nil
		}
	}
	return change, change.Theme != nil || len(change.Palettes) > 0
}
