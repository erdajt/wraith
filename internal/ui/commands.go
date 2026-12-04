package ui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/commandline"
)

// parseCommand validates plugin arguments before their input or history changes.
func (a *App) parseCommand(line string) (commandline.Command, bool) {
	parsed := commandline.Parse(line)
	if strings.HasPrefix(parsed.Name, "/") || strings.HasPrefix(parsed.Name, ":") {
		a.notice = "unknown command · /help"
		return parsed, false
	}

	command, _, err := a.resolvePluginCommand(parsed.Name)
	if err != nil {
		a.notice = err.Error()
		if a.notice == "unknown command" {
			a.notice = "unknown command · /help"
		}
		return parsed, false
	}
	if command.Binding.Kind == "plugin" {
		if err := commandline.ValidateArgument(parsed.Argument); err != nil {
			a.notice = err.Error()
			return parsed, false
		}
	}
	return parsed, true
}

// runCommand dispatches a slash command after applying busy and demo restrictions.
func (a *App) runCommand(line string) tea.Cmd {
	parsed, valid := a.parseCommand(line)
	if !valid {
		return nil
	}
	name, arg := parsed.Name, parsed.Argument
	a.rememberInput(strings.TrimSpace("/" + name + " " + strings.TrimSpace(arg)))
	command, bang, _ := a.resolvePluginCommand(name)
	if command.Binding.Kind == "plugin" {
		if !a.actionAllowed("command." + command.Binding.LookupName) {
			return nil
		}
		origin := "action"
		submitted := strings.TrimLeft(line, " \t")
		switch {
		case strings.HasPrefix(submitted, "/"):
			origin = "slash"
		case strings.HasPrefix(submitted, ":"):
			origin = "colon"
		}
		return a.callPluginCommand(command, arg, name, origin, bang)
	}

	switch name {
	case "q", "q!", "qa", "qa!", "wq", "w", "w!":
		if !a.actionAllowed("command." + name) {
			return nil
		}
	}
	return a.runNativeCommand(name, arg)
}

// runNativeCommand dispatches an admitted native name without resolving plugin overrides.
func (a *App) runNativeCommand(name, arg string) tea.Cmd {
	arg = strings.TrimSpace(arg)
	if name == "h" || name == "?" {
		name = "help"
	}
	switch name {
	case "q":
		return a.closeWorkspace(closeRequest{})
	case "q!":
		return a.closeWorkspace(closeRequest{Force: true})
	case "qa", "quit":
		return a.quit()
	case "qa!":
		return a.closeWorkspace(closeRequest{All: true, Force: true})
	case "wq":
		return a.closeWorkspace(closeRequest{All: true, Save: true})
	case "w", "w!":
		return a.submit()
	}

	if a.busy && name != "help" && name != "keymaps" && name != "context" && name != "cancel" && name != "jobs" && name != "history" {
		a.notice = "wait for the current operation or use /cancel"
		return nil
	}
	if a.demo {
		switch name {
		case "help", "keymaps", "h", "?", "context", "settings", "theme", "think", "thinking", "pins", "blocks", "quit", "q":
		default:
			a.notice = "this command is disabled in demo mode"
			return nil
		}
	}

	if strings.HasPrefix(name, "settings.") {
		for _, cmd := range subcommands["settings"] {
			if cmd.Name == name {
				a.settingsCategory(strings.TrimPrefix(name, "settings."))
				return nil
			}
		}
		a.notice = "unknown settings category"
		return nil
	}

	switch name {
	case "reload":
		return a.reloadPlugins()
	case "keymaps":
		var lines []string
		for _, binding := range a.keymaps.Bindings() {
			target := binding.Action
			if binding.Input != "" {
				target = "keys: " + binding.Input
			}
			lines = append(lines, binding.Mode+"  "+binding.Keys+"  "+target+"\n  "+binding.Description)
		}
		a.showText("help", "active keymaps", strings.Join(lines, "\n\n"))
		return nil
	case "env":
		return a.environmentCommand(arg, false)
	case "provider", "providers":
		if arg != "" {
			return a.selectProvider(arg)
		}
		return a.providerMenu()
	case "jobs":
		return a.openJobs()
	case "history":
		return a.openHistory()
	case "model", "models", "think", "settings", "set", "theme", "context", "compact", "cancel", "thinking":
		return a.modelCommand(name, arg)
	case "new", "clear", "chats", "sessions", "resume", "archives", "restore", "export", "retry", "terminal-restart", "quit", "q":
		return a.sessionCommand(name, arg)
	case "help", "h", "?", "instructions", "memory", "remember", "pin", "unpin", "pins", "blocks", "edit", "edit-response":
		return a.memoryCommand(name, arg)
	}
	a.notice = "unknown command · /help"
	return nil
}

// persist saves the session and reports success or failure through the notice bar.
func (a *App) persist(message string) {
	if a.demo {
		a.notice = "demo state is not saved"
		return
	}

	if err := a.Store.Save(a.Session); err != nil {
		a.notice = "save failed: " + err.Error()
	} else {
		a.notice = message
	}
}
