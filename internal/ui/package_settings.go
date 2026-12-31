package ui

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/erdajt/wraith/internal/config"
	"github.com/erdajt/wraith/internal/plugin"
)

// packageSetting finds a setting a loaded package has defined.
func (a *App) packageSetting(path string) (plugin.Setting, bool) {
	i := slices.IndexFunc(a.pluginManifest.Settings, func(s plugin.Setting) bool { return s.Path() == path })
	if i < 0 {
		return plugin.Setting{}, false
	}
	return a.pluginManifest.Settings[i], true
}

// changeSetting gives the setting of a package another value, which config.yaml keeps when it is saved. nothing else in
// the workspace depends on it, so it applies while the assistant works too.
func (a *App) changeSetting(path string, change plugin.SettingChange) error {
	with := func(c config.Config) config.Config { return plugin.WithSetting(c, path, change.Value) }
	if change.Save {
		if err := a.keepInYaml(with); err != nil {
			return err
		}
	}
	a.Config = with(a.Config)
	return nil
}

// lastsUntilStart is said of a saved theme that init.lua replaces.
const lastsUntilStart = " · init.lua chooses its own at each start"

// changeTheme draws in other colors, which config.yaml keeps by the name of the theme when it is saved.
func (a *App) changeTheme(change plugin.ThemeChange) error {
	if change.Save {
		if err := a.keepInYaml(func(c config.Config) config.Config { c.Theme = *change.Theme; return c }); err != nil {
			return err
		}
	}
	a.Config, a.themeRead = change.Apply(a.Config), themeRead{}
	if change.Save && a.overridden("theme") != "" {
		a.notice = "saved the theme" + lastsUntilStart
	}
	a.noteTheme()
	return nil
}

// chooseTheme takes a theme the user named, bare or in quotes, also one that is only being tried out or not there yet.
func (a *App) chooseTheme(value string) {
	name := value
	if quoted := ""; json.Unmarshal([]byte(value), &quoted) == nil {
		name = quoted
	}
	if name == "none" && !slices.Contains(a.themeNames(), name) {
		name = ""
	}
	if err := a.changeTheme(plugin.ThemeChange{Theme: &name, Save: true}); err != nil {
		a.notice = "theme is not saved: " + err.Error()
		return
	}
	a.notice = "saved theme = " + cmp.Or(name, "none")
	if a.overridden("theme") != "" {
		a.notice += lastsUntilStart
	}
	if _, known := a.chosenTheme(); !known && !a.packagesComing() {
		a.sayMissingTheme()
	}
}

// keepInYaml makes a change to config.yaml alone, without what lua set.
func (a *App) keepInYaml(with func(config.Config) config.Config) error {
	if a.demo {
		return nil
	}
	kept, err := config.LoadDirectory(a.Paths.Config)
	if err != nil {
		return err
	}
	return config.Save(config.File(a.Paths.Config), with(kept))
}

// keepSettings carries what was chosen while packages were loaded again over to them. before and theme are what their
// configuration was read with; a value the new ones do not accept is left behind.
func (a *App) keepSettings(next plugin.Manifest, before map[string]map[string]any, theme string) config.Config {
	c := next.Config
	if a.Config.Theme != theme {
		c.Theme = a.Config.Theme
	}
	for name, values := range a.Config.Packages {
		for key, value := range values {
			path := "packages." + name + "." + key
			old, known := before[name][key]
			setting, defined := a.packageSetting(path)
			if reflect.DeepEqual(old, value) || !known && defined && reflect.DeepEqual(setting.Default, value) {
				continue
			}
			if kept := plugin.WithSetting(c, path, value); plugin.CheckSettings(kept, next.Settings) == nil {
				c = kept
			}
		}
	}
	return c
}

// chooseSetting saves what the user typed or picked for the setting of a package.
func (a *App) chooseSetting(s plugin.Setting, text string) {
	var value any
	if _, isText := s.Default.(string); isText || json.Unmarshal([]byte(text), &value) != nil {
		value = text
	}
	err := s.Accepts(value)
	if err == nil {
		err = a.changeSetting(s.Path(), plugin.SettingChange{Value: value, Save: true})
	}
	if err != nil {
		a.notice = err.Error()
		return
	}
	a.workspaceEvents.chosen = append(a.workspaceEvents.chosen, s.Path())
	a.notice = "saved " + s.Path() + " = " + text
}

// settingChoices lists the values of a package's setting the user can pick from.
func settingChoices(s plugin.Setting) []string {
	var choices []string
	for _, value := range s.Values {
		choices = append(choices, fmt.Sprint(value))
	}
	if _, truth := s.Default.(bool); truth && len(choices) == 0 {
		return []string{"true", "false"}
	}
	return choices
}

// unknownSettings lists what config.yaml holds for a loaded package that has no such setting.
func (a *App) unknownSettings() (unknown []string) {
	for _, s := range a.pluginManifest.Settings {
		for name := range a.Config.Packages[s.Package] {
			path := "packages." + s.Package + "." + name
			if _, found := a.packageSetting(path); !found && !slices.Contains(unknown, path) {
				unknown = append(unknown, path)
			}
		}
	}
	slices.Sort(unknown)
	return unknown
}

// observeConfig tells packages which settings changed since they were told last, and which of theirs the user chose,
// also with the value it had. themes that came as files are a change of themes. values are left out: a provider's may be a key.
func (a *App) observeConfig() {
	state := &a.workspaceEvents
	before, chosen := state.config, state.chosen
	came := !slices.Equal(state.themes, a.pluginManifest.Themes)
	if before != nil && len(chosen) == 0 && !came && reflect.DeepEqual(*before, a.Config) {
		return
	}
	state.chosen, state.themes = nil, a.pluginManifest.Themes
	now := a.Config
	if state.config = &now; before == nil {
		return
	}
	changed := changedSettings(settingValues(*before), settingValues(now), "")
	if came {
		changed = append(changed, "themes")
	}
	if len(changed)+len(chosen) == 0 {
		return
	}
	if waiting := state.pending["config_changed"]; waiting != nil {
		changed = append(changed, waiting["changed"].([]string)...)
		chosen = append(chosen, waiting["chosen"].([]string)...)
	}
	slices.Sort(changed)
	slices.Sort(chosen)
	state.sequence++
	state.pending["config_changed"] = map[string]any{"sequence": state.sequence, "changed": append([]string{}, slices.Compact(changed)...), "chosen": append([]string{}, slices.Compact(chosen)...)}
}

// settingValues is a configuration by the names of its settings.
func settingValues(c config.Config) map[string]any {
	var values map[string]any
	data, _ := json.Marshal(c)
	_ = json.Unmarshal(data, &values)
	return values
}

// changedSettings names what differs between two configurations: a setting by its path, a list, a profile or a palette whole.
func changedSettings(before, after map[string]any, prefix string) []string {
	names := maps.Clone(before)
	if names == nil {
		names = map[string]any{}
	}
	maps.Copy(names, after)
	var changed []string
	for name := range names {
		if reflect.DeepEqual(before[name], after[name]) {
			continue
		}
		old, wasGroup := before[name].(map[string]any)
		now, isGroup := after[name].(map[string]any)
		if (wasGroup || isGroup) && strings.Count(prefix, ".") < 2 && prefix+name != "providers" && prefix != "themes." {
			changed = append(changed, changedSettings(old, now, prefix+name+".")...)
			continue
		}
		changed = append(changed, prefix+name)
	}
	return changed
}
