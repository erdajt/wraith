package ui

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

// settingsMenu opens the top-level settings categories.
func (a *App) settingsMenu() tea.Cmd {
	a.popup = &menu{Kind: "settings", Title: "settings", Hints: "e edits config.yaml", Items: []item{
		{"model", "category.model", "model, thinking, context, startup"},
		{"execution", "category.execution", "tool calls, jobs, output"},
		{"context", "category.context", "capacity, compaction policy and threshold"},
		{"appearance", "category.appearance", "themes, transparency, thinking, mouse"},
		{"terminals", "category.terminals", "colors, scrollback, shell"},
		{"keys and editor", "category.keys", "leader, command bindings, editor"},
		{"packages", "category.packages", "the mode, and what else the packages let you choose"},
		{"all settings", "edit", "config.yaml"},
	}}
	return nil
}

// settingsCategory lists category values while hiding provider credentials from the ui.
func (a *App) settingsCategory(category string) {
	groups := map[string][]string{
		"model":      {"provider", "model", "thinking", "context", "reply_limit", "threads", "auto_start", "titles", "providers"},
		"execution":  {"execution.tool_calls", "execution.max_jobs", "execution.output_context", "execution.capture_bytes", "execution.tail_bytes", "execution.file_history_bytes", "execution.file_history_records"},
		"context":    {"context", "compact.mode", "compact.threshold", "compact.keep_turns", "compact.budget"},
		"appearance": {"theme", "appearance.background", "appearance.thinking", "appearance.mouse", "appearance.mouse_scroll_lines", "appearance.mouse_auto_copy", "appearance.preview_lines", "appearance.prompt_max_lines", "appearance.prompt_border", "appearance.header_model", "appearance.user_highlight", "appearance.activity_shine", "animations", "tips", "themes"},
		"terminals":  {"terminal.background", "terminal.foreground", "terminal.scrollback", "terminal.directory", "shell"},
		"keys":       {"leader", "bindings", "keys", "keymaps", "key_timeout", "escape_cancels", "editor", "clipboard"},
	}
	defined, unknown := a.packageSettings()
	groups["packages"] = defined
	data := settingValues(a.Config)
	items := []item{}
	for _, key := range groups[category] {
		b, _ := json.Marshal(settingAt(data, key))
		if key == "context" {
			b = []byte(fmt.Sprintf("%d · %s / %s", a.contextLimit(), a.Config.Provider, a.Session.Model))
		}
		if key == "providers" {
			b = []byte("edit provider profiles and credentials")
		}
		detail := string(b)
		for _, overridden := range a.pluginManifest.Overridden {
			if key == overridden || strings.HasPrefix(key, overridden+".") || strings.HasPrefix(overridden, key+".") {
				detail += " · init.lua on reload"
				break
			}
		}
		items = append(items, item{Label: key, Value: key, Detail: detail})
	}
	if category == "packages" {
		for _, path := range unknown {
			items = append(items, item{path, "edit", "no setting of this package · edit config.yaml"})
		}
	}
	items = append(items, item{"edit config.yaml", "edit", "all values, custom palettes and key bindings"})
	a.popup = &menu{Kind: "settings", Title: "settings · " + category, Hints: "e edits config.yaml", Items: items}
}

// settingAt is the value of a setting among those of a configuration.
func settingAt(values map[string]any, key string) any {
	group, name := holder(values, key)
	return group[name]
}

// standing is the row of a choice that holds now, or the first one.
func standing(items []item, now string) int {
	return max(0, slices.IndexFunc(items, func(i item) bool { return i.Label == now }))
}
