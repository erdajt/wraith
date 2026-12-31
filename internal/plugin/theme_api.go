package plugin

import (
	"maps"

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
func (e *engine) installThemes(api *lua.LTable) {
	written := e.manifest.Config.Themes
	api.RawSetString("theme", e.L.SetFuncs(e.L.NewTable(), map[string]lua.LGFunction{
		"register": func(L *lua.LState) int {
			name := L.CheckString(1)
			if len(name) == 0 || len(name) > 80 {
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
