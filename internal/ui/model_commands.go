package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/config"
)

// modelCommand dispatches model, thinking, theme and context commands.
// think without a level opens the model list, where the level is chosen on the model's own row.
func (a *App) modelCommand(name, arg string) tea.Cmd {
	switch name {
	case "model":
		if arg != "" {
			return a.set("model", arg)
		}

		a.catalogSerial++
		serial, client := a.catalogSerial, a.Client
		a.popup = &menu{Kind: "models-loading", Title: "loading models", Hints: "esc closes"}
		return func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
			defer cancel()

			models, err := client.Models(ctx)
			return modelsMsg{Serial: serial, Models: models, Err: err}
		}
	case "think":
		if arg != "" {
			return a.set("thinking", arg)
		}

		return a.modelCommand("model", "")
	case "settings":
		return a.settingsMenu()
	case "set":
		key, value, ok := strings.Cut(arg, " ")
		if !ok {
			a.notice = "usage: /set context 16384 · /set editor [\"nvim\"]"
			b, _ := json.Marshal(a.Config)
			var values map[string]any
			_ = json.Unmarshal(b, &values)
			_, owned := a.packageSetting(key)
			if group, _ := holder(values, key); key != "" && group == nil && !owned {
				a.notice = config.Unknown(key).Error()
			}
			return nil
		}
		return a.set(key, strings.TrimSpace(value))
	case "theme":
		if arg != "" {
			return a.set("theme", arg)
		}

		themes := config.BuiltinThemes()
		for name, p := range a.Config.Themes {
			themes[name] = p
		}

		items := []item{}
		for name := range themes {
			items = append(items, item{name, name, ""})
		}
		sort.Slice(items, func(i, j int) bool { return items[i].Label < items[j].Label })
		a.popup = &menu{Kind: "theme", Title: "choose a theme", Items: items, Index: standing(items, a.Config.Theme)}
	case "context":
		a.notice = fmt.Sprintf("~%d / %d context tokens · room kept for a reply %d · %d ledger facts · %d pins · %d archives · measured last prompt %d", a.chatUsed(), a.contextLimit(), a.reserve(), len(a.Session.Facts), len(a.Session.Pins), len(a.Session.Archives), a.Session.Usage.Prompt)
		if limit := a.Info.ContextLimit; limit > a.contextLimit() {
			a.notice += fmt.Sprintf(" · the model takes up to %d · /set context", limit)
		}
		if use := a.instructionUse(); use != "" {
			a.notice += " · instructions: " + use
		}
	case "compact":
		return a.later("compact", "compaction", true, func() tea.Cmd { return a.compactWith(arg) })
	case "cancel":
		a.cancelAll()
	}
	return nil
}
