package config

import (
	"fmt"
	"regexp"
	"slices"
	"time"
)

// moved are the settings a package has now, with what an older build wrote when the user had chosen nothing.
var moved = []struct{ from, owner, name, unchosen string }{
	{"mode", "approval", "mode", "manual"},
	{"auto_share", "approval", "share", "mode"},
	{"command_timeout", "command", "timeout", "10m"},
	{"foreground_wait", "command", "wait", "2m"},
}

// Unknown says that there is no such setting, or where one is now that a package has taken over.
func Unknown(path string) error {
	for _, m := range moved {
		if path == "execution."+m.from {
			return fmt.Errorf("%s is now packages.%s.%s, an option of the %s package", path, m.owner, m.name, m.owner)
		}
	}
	return fmt.Errorf("unknown setting: %s", path)
}

// Misplaced says where a setting went that settings from a script still hold under its old name.
func Misplaced(fields map[string]any) error {
	execution, _ := fields["execution"].(map[string]any)
	for _, m := range moved {
		if _, there := execution[m.from]; there {
			return Unknown("execution." + m.from)
		}
	}
	return nil
}

// carryMoved gives a package what a file says under the old name of one of its settings, and reports whether the file
// had any. what the file already says under the new name holds, and what no user chose is not carried over. sharing
// everything unasked went for the shells as well, which are no business of a package. the first three versions wrote
// that nothing is shared for everyone.
func carryMoved(fields map[string]any) (bool, error) {
	execution, _ := fields["execution"].(map[string]any)
	version, found := fmt.Sprint(fields["version"]), false
	for _, m := range moved {
		value, ok := execution[m.from]
		if !ok {
			continue
		}
		delete(execution, m.from)
		found = true

		switch {
		case value == true:
			value = "on"
		case value == false:
			value = "off"
		case m.from == "mode" && value == "agent":
			value = "manual"
		case m.owner == "command":
			value = bounded(value)
		}
		if m.from == "auto_share" && value == "on" {
			if err := put(fields, true, "terminal", "share"); err != nil {
				return false, err
			}
		}
		if value == nil || value == m.unchosen || m.from == "auto_share" && value == "off" && slices.Contains([]string{"1", "2", "3"}, version) {
			continue
		}
		if err := put(fields, value, "packages", m.owner, m.name); err != nil {
			return false, err
		}
	}
	return found, nil
}

// plain is a time as a package reads it.
var plain = regexp.MustCompile(`^(\d+(\.\d*)?(h|m|s|ms))+$`)

// bounded brings a time an older build accepted into what a package takes: up to a day, no finer than a millisecond.
func bounded(value any) any {
	text, _ := value.(string)
	asked, err := time.ParseDuration(text)
	if err != nil {
		return value
	}
	limit := min(max(asked, time.Millisecond), 24*time.Hour)
	if limit == asked && plain.MatchString(text) {
		return value
	}
	return limit.Round(time.Millisecond).String()
}

// put sets a value of a file at a path, unless one is there.
func put(fields map[string]any, value any, path ...string) error {
	last := len(path) - 1
	for _, name := range path[:last] {
		inner, ok := fields[name].(map[string]any)
		if !ok && fields[name] != nil {
			return fmt.Errorf("%s has no settings", name)
		} else if !ok {
			inner = map[string]any{}
			fields[name] = inner
		}
		fields = inner
	}
	if _, there := fields[path[last]]; !there {
		fields[path[last]] = value
	}
	return nil
}
