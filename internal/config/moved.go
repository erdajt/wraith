package config

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"
)

// moved are the settings a package has now, with what an older build wrote when the user had chosen nothing.
var moved = []struct{ from, owner, name, unchosen string }{
	{"execution.mode", "approval", "mode", "manual"},
	{"execution.auto_share", "approval", "share", "mode"},
	{"execution.command_timeout", "command", "timeout", "10m"},
	{"execution.foreground_wait", "command", "wait", "2m"},
	{"terminal.overlay_width", "rift", "scratch_width", "0.7"},
	{"terminal.overlay_height", "rift", "scratch_height", "0.6"},
	{"terminal.split_width", "rift", "side_width", "0.4"},
	{"terminal.share", "rift", "share", "false"},
	{"keys.terminal_overlay", "rift", "scratch_key", "alt+e"},
	{"keys.terminal_split", "rift", "side_key", "alt+s"},
	{"keys.terminal_unfocus", "rift", "unfocus_key", `ctrl+\`},
	{"appearance.latest_user", "statusline", "latest_prompt", "true"},
	{"keys.agent_next", "agents", "next_key", "alt+l"},
	{"keys.agent_previous", "agents", "previous_key", "alt+h"},
	{"keys.output_share", "tasks", "share_key", "ctrl+g"},
	{"keys.output_editor", "tasks", "editor_key", "ctrl+o"},
	{"keys.job_cancel", "tasks", "stop_key", "ctrl+x"},
	{"environment.scope", "veil", "scope", "directory"},
	{"keys.env_edit", "veil", "edit_key", "e"},
	{"keys.env_new", "veil", "new_key", "n"},
	{"keys.env_remove", "veil", "remove_key", "d"},
	{"keys.env_scope", "veil", "scope_key", "g"},
}

// shellActions are actions of keys before the shells were a package's, with the setting that key has now.
var shellActions = map[string]string{"terminal.overlay": "scratch_key", "terminal.side": "side_key"}

var chord = regexp.MustCompile(`(?i)^<([CAM]-[^<>]+|F\d+)>$`)

// spoken are the words yaml may use for true and false. for the setting of a package they would be texts.
var spoken = map[string]bool{
	"y": true, "Y": true, "yes": true, "Yes": true, "YES": true, "on": true, "On": true, "ON": true,
	"n": false, "N": false, "no": false, "No": false, "NO": false, "off": false, "Off": false, "OFF": false,
}

// UnknownAction says that a key cannot do this, or what it does it with now that a package has taken over.
func UnknownAction(action string) error {
	if setting := shellActions[action]; setting != "" {
		return fmt.Errorf("%s is now the key packages.%s.%s, or the action command.terminal", action, "rift", setting)
	}
	return fmt.Errorf("unknown action %s", action)
}

// gone are settings with nothing in their place, and why.
var gone = map[string]string{"appearance.response_status": "what the assistant does stands in the bottom row only"}

// Unknown says that there is no such setting, or where one is now that a package has taken over.
func Unknown(path string) error {
	if why := gone[path]; why != "" {
		return fmt.Errorf("there is no %s any more: %s", path, why)
	}
	for _, m := range moved {
		if path == m.from {
			return fmt.Errorf("%s is now packages.%s.%s, an option of the %s package", path, m.owner, m.name, m.owner)
		}
	}
	return fmt.Errorf("unknown setting: %s", path)
}

// Misplaced says what became of a setting that settings from a script still hold under its old name.
func Misplaced(fields map[string]any) error {
	old := slices.Collect(maps.Keys(gone))
	for _, m := range moved {
		old = append(old, m.from)
	}
	for _, path := range old {
		group, name, _ := strings.Cut(path, ".")
		settings, _ := fields[group].(map[string]any)
		if _, there := settings[name]; there {
			return Unknown(path)
		}
	}
	return nil
}

// carryMoved gives a package what a file says under the old name of one of its settings, and reports whether the file
// had any. what the file already says under the new name holds, and what no user chose is not carried over. sharing
// everything unasked went for the shells as well, and so did the key that shares an output. the key that follows one
// stays for a draft and is the package's as well. the first three versions wrote that nothing is shared for everyone.
func carryMoved(fields map[string]any) (bool, error) {
	version, found := fmt.Sprint(fields["version"]), false
	for _, m := range moved {
		group, name, _ := strings.Cut(m.from, ".")
		settings, _ := fields[group].(map[string]any)
		value, ok := settings[name]
		if !ok {
			continue
		}
		delete(settings, name)
		found = true

		if text, _ := value.(string); m.unchosen == "true" || m.unchosen == "false" || name == "auto_share" {
			if said, word := spoken[text]; word {
				value = said
			}
		}
		switch {
		case m.owner == "approval" && value == true:
			value = "on"
		case m.owner == "approval" && value == false:
			value = "off"
		case name == "mode" && value == "agent":
			value = "manual"
		case m.owner == "command":
			value = bounded(value)
		}
		if name == "auto_share" && value == "on" {
			if err := put(fields, true, "packages", "rift", "share"); err != nil {
				return false, err
			}
		}
		if value == nil || fmt.Sprint(value) == m.unchosen || name == "auto_share" && value == "off" && slices.Contains([]string{"1", "2", "3"}, version) {
			continue
		}
		if name == "output_share" {
			if err := put(fields, value, "packages", "rift", "share_key"); err != nil {
				return false, err
			}
		}
		if err := put(fields, value, "packages", m.owner, m.name); err != nil {
			return false, err
		}
	}

	if left, there := fields["environment"]; there {
		if group, ok := left.(map[string]any); left == nil || ok && len(group) == 0 {
			delete(fields, "environment")
			found = true
		}
	}

	keys, _ := fields["keys"].(map[string]any)
	if follow := keys["output_follow"]; follow != nil && follow != "ctrl+t" && !slices.Contains([]string{"5", "6", "7"}, version) {
		if err := put(fields, follow, "packages", "tasks", "follow_key"); err != nil {
			return false, err
		}
		found = true
	}

	kept := []any{}
	mappings, _ := fields["keymaps"].([]any)
	for _, entry := range mappings {
		mapping, _ := entry.(map[string]any)
		setting := shellActions[fmt.Sprint(mapping["action"])]
		if setting == "" {
			kept = append(kept, entry)
			continue
		}
		found = true
		packages, _ := fields["packages"].(map[string]any)
		shells, _ := packages["rift"].(map[string]any)
		if key, _ := mapping["keys"].(string); shells[setting] == nil && mapping["mode"] == "*" && chord.MatchString(key) {
			if err := put(fields, key, "packages", "rift", setting); err != nil {
				return false, err
			}
			continue
		}
		mapping["action"] = "command.terminal"
		kept = append(kept, entry)
	}
	if len(mappings) > 0 {
		fields["keymaps"] = kept
	}
	return found, nil
}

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
