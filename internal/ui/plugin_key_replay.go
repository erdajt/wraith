package ui

import (
	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/keymap"
	"github.com/erdajt/wraith/internal/plugin"
)

// replayPluginKey resolves a complete chord after publication without changing its input owner.
func (a *App) replayPluginKey(effect plugin.Effect) (tea.Cmd, string, bool) {
	request, ok := effect.Data.(plugin.KeyReplay)
	if !ok {
		a.notice = "lua key replay: invalid request"
		return nil, "", false
	}
	if request.Target != a.pluginInputTarget() || request.Session != a.Session.ID || request.Mode != a.inputMode() {
		a.notice = "lua key replay discarded after input changed"
		return nil, "", false
	}
	keys, err := keymap.Parse(effect.Argument)
	if err != nil {
		a.notice = "lua key replay: " + err.Error()
		return nil, "", false
	}

	if len(keys) == 1 {
		switch keys[0] {
		case "ctrl+q", a.Config.Keys["quit"]:
			a.keyPending = nil
			return a.quit(), "app.quit", true
		case "ctrl+c", a.Config.Keys["cancel"]:
			a.keyPending = nil
			return a.cancelInput(), "operation.cancel", true
		}
	}

	match := a.lookupSurfaceKeys(keys)
	if match.Exact && match.Action != "" {
		if !a.actionAllowed(match.Action) {
			return nil, "", false
		}
		return a.runAction(match.Action, ""), match.Action, true
	}

	sequence := effect.Argument
	if match.Exact {
		sequence = match.Input
	}
	if !a.inputAvailable() {
		a.notice = "lua key replay: native input is unavailable in " + a.inputMode()
		return nil, "", false
	}
	if _, err := keymap.ParseInput(sequence); err != nil {
		a.notice = "lua key replay: " + err.Error()
		return nil, "", false
	}
	return a.feedInput(sequence), "input.feed", true
}
