package config

import (
	"fmt"
	"regexp"
)

// KeyName is the form of the names of packages, their settings and what else they register.
var KeyName = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)

// validatePackages checks the form of what is set for packages. what a value may be is known to the package alone,
// which may not be loaded.
func (c Config) validatePackages() error {
	for name, values := range c.Packages {
		for key, value := range values {
			if !KeyName.MatchString(name) || !KeyName.MatchString(key) {
				return fmt.Errorf("packages.%s.%s is no name of a setting", name, key)
			}
			items, list := value.([]any)
			if !list {
				items = []any{value}
			}
			for _, item := range items {
				switch item.(type) {
				case string, bool, int, int64, uint64, float64:
				default:
					return fmt.Errorf("packages.%s.%s must be text, a number, true, false or a list of them", name, key)
				}
			}
		}
	}
	return nil
}
