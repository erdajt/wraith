package ui

import (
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
	if change.Save && !a.demo {
		kept, err := config.LoadDirectory(a.Paths.Config)
		if err != nil {
			return err
		}
		kept = plugin.WithSetting(kept, path, change.Value)
		if err := kept.Validate(); err != nil {
			return err
		}
		if err := config.Save(config.File(a.Paths.Config), kept); err != nil {
			return err
		}
	}
	a.Config = plugin.WithSetting(a.Config, path, change.Value)
	return nil
}

// keepSettings carries what was chosen while packages were loaded again over to them. before is what their
// configuration was read with; a value the new ones do not accept is left behind.
func (a *App) keepSettings(next plugin.Manifest, before map[string]map[string]any) config.Config {
	c := next.Config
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

// packageSettings lists the settings of the loaded packages, and what config.yaml holds for one that has no such
// setting.
func (a *App) packageSettings() (defined, unknown []string) {
	for _, s := range a.pluginManifest.Settings {
		defined = append(defined, s.Path())
		for name := range a.Config.Packages[s.Package] {
			path := "packages." + s.Package + "." + name
			if _, found := a.packageSetting(path); !found && !slices.Contains(unknown, path) {
				unknown = append(unknown, path)
			}
		}
	}
	slices.Sort(defined)
	slices.Sort(unknown)
	return defined, unknown
}

// observeConfig tells packages which settings changed since they were told last, and which of theirs the user chose,
// also with the value it had. values are left out: a provider's may be a key.
func (a *App) observeConfig() {
	state := &a.workspaceEvents
	before, chosen := state.config, state.chosen
	if before != nil && len(chosen) == 0 && reflect.DeepEqual(*before, a.Config) {
		return
	}
	state.chosen = nil
	now := a.Config
	if state.config = &now; before == nil {
		return
	}
	changed := changedSettings(settingValues(*before), settingValues(now), "")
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

// changedSettings names what differs between two configurations: a setting by its path, a list or a profile whole.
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
		if (wasGroup || isGroup) && strings.Count(prefix, ".") < 2 && prefix+name != "providers" {
			changed = append(changed, changedSettings(old, now, prefix+name+".")...)
			continue
		}
		changed = append(changed, prefix+name)
	}
	return changed
}
