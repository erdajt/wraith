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
		{"execution", "category.execution", "mode, tool calls, jobs, output"},
		{"context", "category.context", "capacity, compaction policy and threshold"},
		{"appearance", "category.appearance", "themes, transparency, thinking, mouse"},
		{"terminals", "category.terminals", "colors, scrollback, shell"},
		{"keys and editor", "category.keys", "leader, command bindings, editor"},
		{"packages", "category.packages", "what else the packages let you choose"},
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
		"keys":       {"leader", "bindings", "default_bindings", "keys", "keymaps", "key_timeout", "escape_cancels", "editor", "clipboard"},
	}
	data := settingValues(a.Config)
	items := []item{}
	for _, key := range groups[category] {
		b, _ := json.Marshal(settingAt(data, key))
		if key == "context" {
			b = []byte(fmt.Sprintf("%d · %s / %s", a.contextLimit(), a.Config.Provider, a.Session.Model))
		}
		if key == "theme" && a.Config.Theme == "" {
			b = []byte("none · the colors of your terminal")
		} else if key == "theme" && !slices.Contains(a.themeNames(), a.Config.Theme) {
			b = append(b, " · not loaded"...)
		}
		if key == "providers" {
			b = []byte("edit provider profiles and credentials")
		}
		items = append(items, item{Label: key, Value: key, Detail: string(b) + a.overridden(key)})
	}

	for _, s := range a.pluginManifest.Settings {
		_, known := groups[s.Section]
		if s.Section == category || !known && category == "packages" {
			b, _ := json.Marshal(settingAt(data, s.Path()))
			items = append(items, item{s.Package + " · " + s.Name, s.Path(), string(b) + a.overridden(s.Path())})
		}
	}
	slices.SortStableFunc(items[len(groups[category]):], func(x, y item) int { return strings.Compare(x.Label, y.Label) })
	if category == "packages" {
		for _, path := range a.unknownSettings() {
			items = append(items, item{path, "edit", "no setting of this package · edit config.yaml"})
		}
	}
	items = append(items, item{"edit config.yaml", "edit", "all values, custom palettes and key bindings"})
	a.popup = &menu{Kind: "settings", Title: "settings · " + category, Hints: "e edits config.yaml", Items: items}
}

// themeMenu lists the themes there are, and none.
func (a *App) themeMenu() {
	items := []item{{"none", "theme=", "the colors of your terminal"}}
	names := a.themeNames()
	for _, name := range names {
		items = append(items, item{name, "theme=" + name, ""})
	}
	if a.Config.Theme != "" && !slices.Contains(names, a.Config.Theme) {
		items = append(items, item{a.Config.Theme, "theme=" + a.Config.Theme, "not loaded"})
	}
	now := slices.IndexFunc(items, func(i item) bool { return i.Value == "theme="+a.Config.Theme })
	a.popup = &menu{Kind: "value", Title: "theme", Items: items, Index: now}
}

// overridden is what a row says of a setting that init.lua sets again.
func (a *App) overridden(key string) string {
	for _, set := range a.pluginManifest.Overridden {
		if key == set || strings.HasPrefix(key, set+".") || strings.HasPrefix(set, key+".") {
			return " · init.lua on reload"
		}
	}
	return ""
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
