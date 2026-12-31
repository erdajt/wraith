package ui

import (
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/erdajt/wraith/internal/plugin"
)

// missingTheme is a chosen theme nobody has registered, since when, and what the user was told of it.
type missingTheme struct {
	name, said string
	since      time.Time
}

// themeRead is what the file of the chosen theme gave when it was read.
type themeRead struct {
	file    plugin.ThemeFile
	palette palette
	err     error
}

// chosenTheme gives the colors of the chosen theme, and whether there are any or none are asked for. one that is a file
// is read the first time it is drawn, and again when it is chosen again or the packages are.
func (a *App) chosenTheme() (palette, bool) {
	name := a.Config.Theme
	if p, known := a.Config.Themes[name]; known || name == "" {
		return p, true
	}
	file, there := a.pluginManifest.ThemeFile(name)
	if !there {
		return palette{}, false
	}
	if a.themeRead.file != file {
		a.themeRead.file = file
		a.themeRead.palette, a.themeRead.err = file.Read()
	}
	return a.themeRead.palette, a.themeRead.err == nil
}

// noteTheme tells the user once that the theme they chose is not there, and takes that back when it comes. packages
// bring their themes as they load, so it waits until all of them have had their time.
func (a *App) noteTheme() {
	missing, name := &a.missingTheme, a.Config.Theme
	if _, known := a.chosenTheme(); known {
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

// awaitsTheme reports whether nobody was told that the chosen theme, which is not there, is missing.
func (a *App) awaitsTheme() bool {
	return a.missingTheme.said == "" || a.missingTheme.name != a.Config.Theme
}

// packagesComing reports whether packages load or are about to, also behind a reply that has to end first.
func (a *App) packagesComing() bool {
	return a.withheld() != "" || a.pluginManifest.Starting || a.pluginLoadCancel != nil || slices.ContainsFunc(a.conversations(), func(c *conversation) bool {
		return slices.ContainsFunc(c.deferred, func(d deferredChange) bool { return d.key == "reload" })
	})
}

// themeNames are the themes there are, read or not.
func (a *App) themeNames() []string {
	names := slices.Collect(maps.Keys(a.Config.Themes))
	for _, file := range a.pluginManifest.Themes {
		names = append(names, file.Name)
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// sayMissingTheme puts it behind a notice that is there, unless that one only says that all is well.
func (a *App) sayMissingTheme() {
	said := "no theme is called " + a.Config.Theme + ", so the terminal's colors are shown: packages bring themes, docs/themes.md says how to add one"
	if len(a.themeNames()) > 0 {
		said += "; /settings.appearance lists those there are"
	}
	if a.themeRead.err != nil && a.themeRead.file.Name == a.Config.Theme {
		said = "the theme " + a.Config.Theme + " cannot be read, so the terminal's colors are shown: " + clean(scriptFault(a.themeRead.err.Error()))
	}
	a.missingTheme = missingTheme{name: a.Config.Theme, said: said}
	if a.notice != "" && a.notice != modelReady {
		said = a.notice + " · " + said
	}
	a.notice = said
}
