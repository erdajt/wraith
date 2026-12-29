package ui

import (
	"encoding/json"
	"fmt"

	"github.com/erdajt/wraith/internal/modeltool"
	"github.com/erdajt/wraith/internal/plugin"
)

// publishedValue is what a package published, for as long as it stays loaded.
type publishedValue struct {
	plugin.StatusValue
	runtime      *plugin.Runtime
	owner, lease string
}

const (
	maxStatusKeys  = 8
	maxStatusBytes = 8 << 10
)

// publishStatus sets a value of a package, or takes it away.
func (a *App) publishStatus(runtime *plugin.Runtime, effect plugin.Effect) {
	name, key := plugin.PackageOf(effect.Owner), effect.Argument
	values := a.publishedValues()
	a.statusValues = values
	value, set := effect.Data.(plugin.StatusValue)
	if !set {
		delete(values[name], key)
		return
	}
	value, err := a.shareable(value)
	if err != nil {
		a.notice = "lua status: " + a.Variables.Redact(err.Error())
		return
	}

	size := 0
	for owner, kept := range values {
		for k, other := range kept {
			if owner != name || k != key {
				size += len(k) + len(other.Text) + len(other.Data)
			}
		}
	}

	_, known := values[name][key]
	if !known && len(values[name]) >= maxStatusKeys || size+len(key)+len(value.Text)+len(value.Data) > maxStatusBytes {
		a.notice = fmt.Sprintf("lua status: %s publishes more than there is room for · %d keys each, 8 kib together", name, maxStatusKeys)
		return
	}
	if values[name] == nil {
		values[name] = map[string]publishedValue{}
	}
	values[name][key] = publishedValue{StatusValue: value, runtime: runtime, owner: effect.Owner, lease: effect.Lease}
}

// shareable takes private values and control characters out of every string of a value: other packages get it, and draw
// it.
func (a *App) shareable(value plugin.StatusValue) (plugin.StatusValue, error) {
	encoded, err := json.Marshal(value)
	if err != nil {
		return value, err
	}
	encoded, err = modeltool.TransformArguments(encoded, func(text string) (string, error) { return a.Variables.Redact(clean(text)), nil })
	if err != nil {
		return value, err
	}
	var shared plugin.StatusValue
	err = json.Unmarshal(encoded, &shared)
	return shared, err
}

// publishedValues copies the values of the packages that are loaded.
func (a *App) publishedValues() map[string]map[string]publishedValue {
	values := map[string]map[string]publishedValue{}
	for name, kept := range a.statusValues {
		for key, value := range kept {
			if value.runtime != a.plugins || !value.runtime.Surfaces().OwnerValid(value.owner, value.lease) {
				continue
			}
			if values[name] == nil {
				values[name] = map[string]publishedValue{}
			}
			values[name][key] = value
		}
	}
	return values
}
