package ui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

// runCommand submits textual commands without consuming an input surface.
func (a *App) runCommand(line string) tea.Cmd {
	return a.submitCommand(line, commandInputNone)
}

// nativeCommandAllowed checks operation restrictions before native input is consumed.
func (a *App) nativeCommandAllowed(name string) bool {
	if name == "h" || name == "?" {
		name = "help"
	}
	switch name {
	case "q", "q!", "qa", "qa!", "quit", "wq", "w", "w!":
		return true
	}
	if !a.ownOnly(name) {
		return false
	}
	if a.demo {
		switch name {
		case "help", "keymaps", "context", "settings", "theme", "think", "pins", "blocks":
		default:
			a.notice = "this command is disabled in demo mode"
			return false
		}
	}
	return true
}

// runNativeCommand dispatches an admitted native name without resolving plugin overrides.
// a reload replaces the tools the assistant is offered, so it waits for a turn that is under way.
func (a *App) runNativeCommand(name, arg string) tea.Cmd {
	if !a.nativeCommandAllowed(name) {
		return nil
	}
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
		return a.later("reload", "reload of init.lua", true, a.reloadPlugins)
	case "bare":
		return a.askBare()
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
	case "provider":
		if arg != "" {
			return a.selectProvider(arg)
		}
		return a.providerMenu()
	case "login":
		return a.login(arg)
	case "logout":
		return a.logout(arg)
	case "jobs":
		return a.openJobs()
	case "background":
		return a.backgroundWaited()
	case "undo":
		return a.undoChanges()
	case "file-recovery":
		return a.openHistoryRecovery()
	case "history":
		if id, how, _ := strings.Cut(arg, " "); id != "" {
			return a.openOutput(id, strings.TrimSpace(how))
		}
		return a.openHistory()
	case "pending":
		label := a.waiting()
		if label == "" {
			a.notice = "nothing is waiting to be asked"
			return nil
		}
		if how := a.unresolved(); how != "" {
			a.notice = how
			return nil
		}
		if a.held != nil {
			cmd := a.openHeld(true)
			if a.held != nil {
				a.notice = "the " + label + " opens after the current dialog or operation"
			}
			return cmd
		}
		cmd := a.lend(true)
		if a.lent == nil {
			a.notice = "the " + label + " opens after the current dialog or operation"
		}
		return cmd
	case "mode":
		return a.modeCommand(strings.TrimSpace(arg))
	case "model", "think", "settings", "set", "theme", "context", "compact", "cancel":
		return a.modelCommand(name, arg)
	case "clear", "resume", "archives", "restore", "export", "retry", "quit", "q":
		return a.sessionCommand(name, arg)
	case "help", "h", "?", "instructions", "remember", "pin", "unpin", "pins", "edit", "edit-response":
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
