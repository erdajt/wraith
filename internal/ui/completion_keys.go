package ui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

// slashKey handles completion navigation, argument insertion and command selection.
func (a *App) slashKey(k tea.KeyMsg) (tea.Cmd, bool) {
	text, active := a.slashDraft()
	if !active {
		return nil, false
	}

	choices, index, visible := a.completions()
	switch k.String() {
	case "up", "down":
		if !visible || len(choices) == 0 {
			return nil, false
		}
		if k.String() == "up" {
			index = max(0, index-1)
		} else {
			index = min(len(choices)-1, index+1)
		}
		a.completionQuery = text
		a.completionIndex = index
		return nil, true
	case "enter", "tab":
		if visible {
			if len(choices) == 0 {
				if k.String() == "enter" {
					return a.submitCommand("/"+text, commandInputPrompt), true
				}
				a.notice = "no matching command · esc returns to normal mode"
				return nil, true
			}
			choice := choices[index]
			children := false
			for _, command := range a.pluginManifest.CommandCatalog {
				children = children || strings.HasPrefix(command.Binding.LookupName, choice.Name+".")
			}
			_, _, lookupErr := a.resolvePluginCommand(choice.Name)
			executable := lookupErr == nil
			if children && (k.String() == "tab" || !executable) {
				a.Prompt.Set("/" + choice.Name + ".")
				a.completionIndex = 0
				return nil, true
			}
			if choice.NeedsArgument || k.String() == "tab" {
				a.Prompt.Set("/" + choice.Name + " ")
				a.completionIndex = 0
				a.notice = choice.Description + " · enter runs the command"
				return nil, true
			}
			text = choice.Name
		} else if k.String() != "enter" {
			return nil, false
		}

		return a.submitCommand("/"+text, commandInputPrompt), true
	}
	return nil, false
}
