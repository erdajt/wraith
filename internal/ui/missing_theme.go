package ui

import (
	"strings"
	"time"

	"github.com/erdajt/wraith/internal/config"
)

// missingTheme is a chosen theme nobody has registered, since when, and what the user was told of it.
type missingTheme struct {
	name, said string
	since      time.Time
}

// noteTheme tells the user once that the theme they chose is not there, and takes that back when it comes. packages
// bring their themes as they load, so it waits until all of them have had their time.
func (a *App) noteTheme() {
	missing, name := &a.missingTheme, a.Config.Theme
	if a.themeKnown(name) {
		if missing.said != "" {
			a.notice = strings.TrimSuffix(strings.TrimSuffix(a.notice, missing.said), " · ")
		}
		*missing = missingTheme{}
		return
	}
	starting := a.withheld() != "" || a.pluginManifest.Starting || a.pluginLoadCancel != nil
	if missing.name != name || starting && missing.said == "" {
		*missing = missingTheme{name: name, since: time.Now()}
	} else if missing.said == "" && time.Since(missing.since) >= time.Second {
		a.sayMissingTheme()
	}
}

// themeKnown reports whether there are colors for a theme, or no theme is asked for.
func (a *App) themeKnown(name string) bool {
	_, known := a.Config.Themes[name]
	_, own := config.BuiltinThemes()[name]
	return known || own || name == ""
}

// sayMissingTheme puts it behind a notice that is there, unless that one only says that all is well.
func (a *App) sayMissingTheme() {
	how := "/theme comes with the package themes, /set theme takes another"
	if _, there := a.pluginManifest.LookupCommand("theme"); there {
		how = "/theme shows those there are"
	}
	said := "no theme is called " + a.Config.Theme + ", so the terminal's colors are shown: " + how
	a.missingTheme = missingTheme{name: a.Config.Theme, said: said}
	if a.notice != "" && a.notice != modelReady {
		said = a.notice + " · " + said
	}
	a.notice = said
}
