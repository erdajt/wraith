package ui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

// completionKey handles completion navigation, argument insertion and command selection
// for a slash draft in the prompt and for the colon line.
func (a *App) completionKey(k tea.KeyMsg) (tea.Cmd, bool) {
	text, prefix, active := a.commandDraft()
	if !active {
		return nil, false
	}
	input := commandInputPrompt
	if a.commandMode {
		input = commandInputColon
	}
	draft := func(text string) {
		a.completionIndex = 0
		if a.commandMode {
			a.command, a.completionQuery = text, text
			return
		}
		a.Prompt.Set(prefix + text)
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
		if a.commandMode && text == "" && index == 0 && k.String() == "enter" {
			// an empty colon line keeps its plain meaning unless a suggestion was chosen.
			return nil, false
		}
		if visible {
			if len(choices) == 0 {
				if k.String() == "enter" {
					return a.submitCommand(prefix+text, input), true
				}
				a.notice = "no matching command · esc returns to normal mode"
				return nil, true
			}
			choice := choices[index]
			if _, argument, spaced := strings.Cut(text, " "); spaced {
				// a word the command offers for its argument: tab writes it, enter runs it. a bare argument runs
				// as it is unless a word was chosen.
				if k.String() == "tab" {
					draft(choice.Name)
					return nil, true
				}
				if argument != "" || index > 0 {
					text = choice.Name
				}
				return a.submitCommand(prefix+text, input), true
			}
			children := false
			for _, command := range a.pluginManifest.CommandCatalog {
				children = children || strings.HasPrefix(command.Binding.LookupName, choice.Name+".")
			}
			command, _, lookupErr := a.resolvePluginCommand(choice.Name)
			executable := lookupErr == nil
			native := executable && command.Binding.Kind == "native"
			if children && (k.String() == "tab" || !executable) {
				draft(choice.Name + ".")
				return nil, true
			}
			// a command that is complete without its argument runs from a part of its name too.
			whole := text == choice.Name || executable && command.Optional
			if choice.NeedsArgument && (!whole || native) || k.String() == "tab" {
				draft(choice.Name + " ")
				a.notice = choice.Description + " · enter runs the command"
				return nil, true
			}
			text = choice.Name
		} else if k.String() != "enter" {
			return nil, false
		}

		return a.submitCommand(prefix+text, input), true
	}
	return nil, false
}
