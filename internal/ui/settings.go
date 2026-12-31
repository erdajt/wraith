package ui

import (
	"encoding/json"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/config"
)

// set validates and persists a setting before applying runtime effects.
// a provider setting may be a key, so its value is not written on screen.
func (a *App) set(key, value string) tea.Cmd {
	if !modelSetting(key) {
		return a.change(key, value)
	}
	said := key + " = " + value
	if strings.HasPrefix(key, "providers") {
		said = key
	}
	return a.later("set "+key, said, false, func() tea.Cmd { return a.change(key, value) })
}

// holder gives the group a setting is in and its name there, or no group where there is no such setting.
func holder(values map[string]any, key string) (map[string]any, string) {
	parts := strings.Split(key, ".")
	name := parts[len(parts)-1]
	for _, part := range parts[:len(parts)-1] {
		values, _ = values[part].(map[string]any)
	}
	if _, there := values[name]; !there {
		return nil, name
	}
	return values, name
}

// change validates and saves a setting, and applies it to the running workspace.
func (a *App) change(key, value string) tea.Cmd {
	if a.demo {
		a.notice = "settings are read-only in demo mode"
		return nil
	}

	if key == "provider" {
		return a.selectProvider(value)
	}
	if setting, ok := a.packageSetting(key); ok {
		a.chooseSetting(setting, value)
		return nil
	}
	if key == "theme" {
		a.chooseTheme(value)
		return nil
	}
	if _, ok := a.Config.Providers[a.Config.Provider]; !ok {
		a.notice = config.MissingProvider(a.Config.Provider).Error()
		return nil
	}

	if key == "context" {
		return a.setContext(value)
	}

	if key == "model" {
		return a.selectModel(value, "auto")
	}

	var decoded any
	if err := json.Unmarshal([]byte(value), &decoded); err != nil {
		decoded = value
	}
	before := a.Config
	if on, ok := decoded.(bool); ok && key == "default_bindings" {
		before = before.UseDefaultBindings(on)
	}
	b, _ := json.Marshal(before)
	var data map[string]any
	_ = json.Unmarshal(b, &data)

	group, name := holder(data, key)
	if group == nil {
		a.notice = config.Unknown(key).Error()
		return nil
	}
	_, words := group[name].(string)
	if _, quoted := decoded.(string); words && !quoted && decoded != nil {
		decoded = value
	}
	group[name] = decoded
	b, _ = json.Marshal(data)
	var c config.Config
	if err := json.Unmarshal(b, &c); err != nil {
		a.notice = err.Error()
		return nil
	}

	c.ChangedBindings(before, key)
	if err := c.Validate(); err != nil {
		a.notice = err.Error()
		return nil
	}
	if key == "thinking" {
		if _, err := a.Info.Think(c.Thinking); err != nil {
			a.notice = err.Error()
			return nil
		}
	}

	registry, err := a.buildKeymaps(c)
	if err != nil {
		a.notice = err.Error()
		return nil
	}
	if err := a.saveConfig(c); err != nil {
		a.notice = err.Error()
		return nil
	}
	a.Config, a.keymaps, a.keyPending = c, registry, nil

	if key == "appearance.thinking" {
		a.showThinking = c.Appearance.Thinking
		a.thinkingExpanded = map[string]bool{}
	}

	if key == "appearance.mouse" {
		if c.Appearance.Mouse {
			return tea.EnableMouseCellMotion
		}
		return tea.DisableMouse
	}

	a.notice = "saved " + key + " = " + value

	if strings.HasPrefix(key, "providers") {
		a.notice = "saved provider settings"
		a.Client = a.providerClient(c)
		return a.probe()
	}

	if key == "host" {
		a.Client = a.providerClient(c)
		a.connected = false
		return a.probe()
	}

	if key == "threads" {
		return a.probe()
	}
	return nil
}

// settingMenu opens a setting's picker or hands unrestricted configuration to the editor.
func (a *App) settingMenu(key string) tea.Cmd {
	if strings.HasPrefix(key, "category.") {
		a.settingsCategory(strings.TrimPrefix(key, "category."))
		return nil
	}

	if key == "edit" {
		return a.edit("config", "", -1)
	}

	if key == "provider" {
		return a.providerMenu()
	}

	if key == "context" {
		a.openContextInput()
		return nil
	}

	if key == "model" {
		return a.modelCommand("model", "")
	}

	if key == "theme" {
		a.themeMenu()
		return nil
	}

	if key == "thinking" {
		return a.runCommand("think")
	}

	values := map[string][]string{"execution.file_history_bytes": {"1048576", "8388608", "16777216", "33554432"}, "execution.file_history_records": {"32", "64", "128", "256", "512"}, "key_timeout": {"250", "500", "750", "1000", "1500"}, "execution.capture_bytes": {"1048576", "8388608", "33554432", "67108864"}, "execution.tail_bytes": {"16384", "65536", "262144", "1048576"}, "execution.max_jobs": {"1", "2", "4", "8"}, "reply_limit": {"0", "4096", "16384", "65536"}, "compact.mode": {"ask", "auto", "manual"}, "compact.threshold": {"0.7", "0.8", "0.9", "0.95"}, "terminal.background": {"inherit", "theme"}, "appearance.background": {"theme", "inherit"}, "appearance.activity_shine": {"true", "false"}, "appearance.response_status": {"true", "false"}, "appearance.user_highlight": {"true", "false"}, "appearance.mouse_auto_copy": {"true", "false"}, "appearance.prompt_border": {"true", "false"}, "appearance.mouse": {"true", "false"}, "appearance.mouse_scroll_lines": {"1", "3", "5", "10", "20"}, "appearance.header_model": {"auto", "show", "hide"}, "appearance.prompt_max_lines": {"0", "1", "3", "6", "12", "20"}, "appearance.preview_lines": {"0", "3", "6", "12", "20"}, "appearance.thinking": {"true", "false"}, "animations": {"true", "false"}, "tips": {"true", "false"}, "execution.tool_calls": {"0", "50", "150", "500"}, "execution.output_context": {"1024", "4096", "8192", "16384"}, "auto_start": {"true", "false"}, "threads": {"0", "4", "6", "8"}, "terminal.overlay_width": {"0.4", "0.5", "0.6", "0.7", "0.8", "0.9", "0.95"}, "terminal.overlay_height": {"0.3", "0.4", "0.5", "0.6", "0.7", "0.8", "0.9"}, "terminal.split_width": {"0.25", "0.3", "0.4", "0.5", "0.6", "0.7"}}
	if setting, ok := a.packageSetting(key); ok {
		values[key] = settingChoices(setting)
	}
	if len(values[key]) == 0 {
		return a.edit("config", "", -1)
	}

	encoded, _ := json.Marshal(settingAt(settingValues(a.Config), key))
	now, choices := strings.Trim(string(encoded), `"`), values[key]
	if !slices.Contains(choices, now) {
		choices = append([]string{now}, choices...)
	}
	items := []item{}
	for _, v := range choices {
		items = append(items, item{v, key + "=" + v, ""})
	}
	a.popup = &menu{Kind: "value", Title: key, Items: items, Index: standing(items, now)}
	return nil
}
