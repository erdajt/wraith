package ui

import (
	"slices"
	"strings"
	"time"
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
	if missing.name != name || missing.said == "" && a.packagesComing() {
		*missing = missingTheme{name: name, since: time.Now()}
	} else if missing.said == "" && time.Since(missing.since) >= time.Second {
		a.sayMissingTheme()
	}
}

// awaitsTheme reports whether the chosen theme is not there and nobody was told that it is missing.
func (a *App) awaitsTheme() bool {
	return !a.themeKnown(a.Config.Theme) && (a.missingTheme.said == "" || a.missingTheme.name != a.Config.Theme)
}

// packagesComing reports whether packages load or are about to, also behind a reply that has to end first.
func (a *App) packagesComing() bool {
	return a.withheld() != "" || a.pluginManifest.Starting || a.pluginLoadCancel != nil || slices.ContainsFunc(a.conversations(), func(c *conversation) bool {
		return slices.ContainsFunc(c.deferred, func(d deferredChange) bool { return d.key == "reload" })
	})
}

// themeKnown reports whether there are colors for a theme, or no theme is asked for.
func (a *App) themeKnown(name string) bool {
	_, known := a.Config.Themes[name]
	return known || name == ""
}

// sayMissingTheme puts it behind a notice that is there, unless that one only says that all is well.
func (a *App) sayMissingTheme() {
	how := "/theme comes with the package themes, /set theme takes another"
	if _, there := a.pluginManifest.LookupCommand("theme"); there {
		how = "/theme shows and installs themes"
	}
	said := "no theme is called " + a.Config.Theme + ", so the terminal's colors are shown: " + how
	a.missingTheme = missingTheme{name: a.Config.Theme, said: said}
	if a.notice != "" && a.notice != modelReady {
		said = a.notice + " · " + said
	}
	a.notice = said
}
