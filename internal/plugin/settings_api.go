package plugin

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/erdajt/wraith/internal/config"
	lua "github.com/yuin/gopher-lua"
)

// Setting is something a package lets the user choose. its value is in the configuration under packages, where the
// default stands as long as nobody chose.
type Setting struct {
	Package, Name, Description, Owner string
	Default                           any
	Values                            []any
}

// SettingChange is the new value of a package's setting, and whether config.yaml keeps it.
type SettingChange struct {
	Value any
	Save  bool
}

// maxSettings bounds the settings of all packages together.
const maxSettings = 256

// Path is where the configuration holds the setting.
func (s Setting) Path() string { return "packages." + s.Package + "." + s.Name }

// Accepts says why a value cannot be one of the setting's.
func (s Setting) Accepts(value any) error {
	if len(s.Values) > 0 && !slices.ContainsFunc(s.Values, func(known any) bool { return reflect.DeepEqual(known, value) }) {
		known := make([]string, len(s.Values))
		for i, v := range s.Values {
			known[i] = fmt.Sprint(v)
		}
		return fmt.Errorf("%s must be one of %s", s.Path(), strings.Join(known, ", "))
	}
	kinds := map[reflect.Kind]string{reflect.String: "text", reflect.Float64: "a number", reflect.Bool: "true or false", reflect.Slice: "a list"}
	if wanted := reflect.ValueOf(s.Default).Kind(); reflect.ValueOf(value).Kind() != wanted {
		return fmt.Errorf("%s must be %s", s.Path(), kinds[wanted])
	}
	return nil
}

// CheckSettings holds the values of a configuration against what the loaded packages accept.
func CheckSettings(c config.Config, settings []Setting) error {
	if len(settings) == 0 {
		return nil
	}
	packages, _ := configValue(c)["packages"].(map[string]any)
	for _, s := range settings {
		values, _ := packages[s.Package].(map[string]any)
		if value, chosen := values[s.Name]; chosen {
			if err := s.Accepts(value); err != nil {
				return err
			}
		}
	}
	return nil
}

// WithDefaults fills in the settings nobody chose a value for.
func WithDefaults(c config.Config, settings []Setting) config.Config {
	for _, s := range settings {
		if _, chosen := c.Packages[s.Package][s.Name]; !chosen {
			c = WithSetting(c, s.Path(), s.Default)
		}
	}
	return c
}

// WithSetting returns a configuration with another value for the setting of a package.
func WithSetting(c config.Config, path string, value any) config.Config {
	parts := strings.SplitN(path, ".", 3)
	packages := maps.Clone(c.Packages)
	if packages == nil {
		packages = map[string]map[string]any{}
	}
	values := maps.Clone(packages[parts[1]])
	if values == nil {
		values = map[string]any{}
	}
	values[parts[2]], packages[parts[1]] = value, values
	c.Packages = packages
	return c
}

// installSettings lets a package say what the user may choose.
func (e *engine) installSettings(api *lua.LTable) {
	api.RawSetString("settings", e.L.SetFuncs(e.L.NewTable(), map[string]lua.LGFunction{
		"define": func(L *lua.LState) int {
			e.registration(L)
			s := Setting{Package: PackageOf(e.owner), Name: L.CheckString(1), Owner: e.owner}
			if e.owner == "config" || !config.KeyName.MatchString(s.Package) {
				L.RaiseError("settings.define is for a package with a name of its own: wraith.plugins.load(module, options, { name = \"notes\" })")
			}
			if !config.KeyName.MatchString(s.Name) {
				L.RaiseError("a setting has a name of lowercase letters, digits, - and _")
			}
			var given any
			L.CheckTable(2).ForEach(func(key, value lua.LValue) {
				switch key.String() {
				case "default":
					s.Default = settingValue(L, value)
				case "given":
					given = settingValue(L, value)
				case "values":
					s.Values, _ = settingValue(L, value).([]any)
				case "description":
					decodeTypedValue(L, value, &s.Description)
				default:
					L.RaiseError("unknown option of a setting: %s", key.String())
				}
			})
			if s.Default == nil {
				L.RaiseError("%s needs a default", s.Path())
			}
			e.manifest.Settings = slices.DeleteFunc(e.manifest.Settings, func(other Setting) bool { return other.Path() == s.Path() })
			if len(e.manifest.Settings) >= maxSettings {
				L.RaiseError("settings exceed %d", maxSettings)
			}

			values, _ := configValue(e.manifest.Config)["packages"].(map[string]any)
			chosen, _ := values[s.Package].(map[string]any)
			value, known := chosen[s.Name]
			if given != nil {
				value = given
				e.override(s.Path())
			} else if !known {
				value = s.Default
			}
			for _, v := range []any{s.Default, value} {
				if err := s.Accepts(v); err != nil {
					L.RaiseError("%v", err)
				}
			}
			e.manifest.Settings = append(e.manifest.Settings, s)
			e.putSetting(L, s.Path(), SettingChange{Value: value})
			return 0
		},
	}))
}

// settingValue reads a value a setting may have. an empty table is a list.
func settingValue(L *lua.LState, value lua.LValue) any {
	decoded, err := decodeValue(value)
	if err != nil {
		L.RaiseError("setting: %v", err)
	}
	if object, ok := decoded.(map[string]any); ok {
		if len(object) > 0 {
			L.RaiseError("a setting is text, a number, true, false or a list of them")
		}
		return []any{}
	}
	return decoded
}

// setSetting changes the setting of a loaded package. one that is to be kept is written to config.yaml by the host.
func (e *engine) setSetting(L *lua.LState, path string, value any, save bool) {
	i := slices.IndexFunc(e.manifest.Settings, func(s Setting) bool { return s.Path() == path })
	if i < 0 {
		L.RaiseError("unknown setting: %s", path)
	}
	if err := e.manifest.Settings[i].Accepts(value); err != nil {
		L.RaiseError("%v", err)
	}
	if e.setup {
		if save {
			L.RaiseError("a setting is saved from a callback, not while the configuration loads")
		}
		e.override(path)
	}
	e.putSetting(L, path, SettingChange{Value: value, Save: save})
}

// override notes that lua says what a setting is.
func (e *engine) override(path string) {
	if !slices.Contains(e.manifest.Overridden, path) {
		e.manifest.Overridden = append(e.manifest.Overridden, path)
	}
}

// putPackages changes the settings of packages that lua set together with others: all of them, or none when one is
// unknown.
func (e *engine) putPackages(L *lua.LState, next config.Config) {
	changed := map[string]any{}
	for name, values := range next.Packages {
		for key, value := range values {
			if !reflect.DeepEqual(value, e.manifest.Config.Packages[name][key]) {
				changed["packages."+name+"."+key] = value
			}
		}
	}

	paths := slices.Sorted(maps.Keys(changed))
	for _, path := range paths {
		if !slices.ContainsFunc(e.manifest.Settings, func(s Setting) bool { return s.Path() == path }) {
			L.RaiseError("unknown setting: %s", path)
		}
	}
	for _, path := range paths {
		e.putSetting(L, path, SettingChange{Value: changed[path]})
	}
}

// putSetting changes the configuration at once. nothing of the host depends on the value, so nothing has to be
// waited for.
func (e *engine) putSetting(L *lua.LState, path string, change SettingChange) {
	if !e.setup {
		e.emit(L, Effect{Name: "setting", Argument: path, Data: change})
	}
	e.manifest.Config = WithSetting(e.manifest.Config, path, change.Value)
}
