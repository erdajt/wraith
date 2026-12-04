package ui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/vim"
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
					if _, valid := a.parseCommand("/" + text); !valid {
						return nil, true
					}
				}
				a.notice = "no matching command · esc returns to normal mode"
				return nil, true
			}
			choice := choices[index]
			children := len(subcommands[choice.Name]) > 0
			for _, command := range a.pluginManifest.Commands {
				children = children || strings.HasPrefix(command.Name, choice.Name+".")
			}
			_, executable := a.actions["command."+choice.Name]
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

		line := "/" + text
		parsed, valid := a.parseCommand(line)
		if !valid {
			return nil, true
		}
		matches := a.pluginCommands(parsed.Name)
		if len(matches) == 0 || matches[0].Name != parsed.Name {
			a.notice = "unknown command · edit the command name or press esc"
			return nil, true
		}
		a.Prompt = vim.New()
		a.completionQuery = ""
		a.completionIndex = 0
		return a.runCommand(line), true
	}
	return nil, false
}
