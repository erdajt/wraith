package ui

import (
	"errors"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/commandline"
	"github.com/erdajt/wraith/internal/plugin"
)

// resolvePluginCommand keeps exact native and literal names ahead of optional bang dispatch.
func (a *App) resolvePluginCommand(name string) (plugin.Command, bool, error) {
	for _, command := range a.pluginManifest.Commands {
		if command.Name == name {
			return command, false, nil
		}
	}
	if _, exact := a.actions["command."+name]; exact || !strings.HasSuffix(name, "!") {
		return plugin.Command{}, false, nil
	}
	if strings.HasSuffix(name, "!!") {
		return plugin.Command{}, false, errors.New("command does not accept bang")
	}

	base := strings.TrimSuffix(name, "!")
	for _, command := range a.pluginManifest.Commands {
		if command.Name != base {
			continue
		}
		if !command.Bang {
			return plugin.Command{}, false, errors.New("command does not accept bang")
		}
		return command, true, nil
	}
	if _, native := a.actions["command."+base]; native {
		return plugin.Command{}, false, errors.New("command does not accept bang")
	}
	return plugin.Command{}, false, nil
}

// callPluginCommand captures one definition and its original input metadata before queuing.
func (a *App) callPluginCommand(command plugin.Command, argument, typed, origin string, bang bool) tea.Cmd {
	if err := commandline.ValidateArgument(argument); err != nil {
		a.notice = err.Error()
		return nil
	}
	call := plugin.CommandCall{Binding: command.Binding(), Argument: argument, TypedName: typed, Origin: origin, SourceOrigin: origin, Bang: bang}
	cmd, err := a.queuePluginRequest(pluginCallbackRequest{Argument: argument, Command: &call})
	if err != nil {
		a.notice = err.Error()
		if a.pluginDepth < 8 {
			a.notice = "lua: " + a.notice
		}
	}
	return cmd
}

// executePluginCommand validates the frozen destination before applying a typed command effect.
func (a *App) executePluginCommand(effect plugin.Effect) (tea.Cmd, string, bool) {
	call, ok := effect.Data.(plugin.CommandCall)
	if !ok {
		a.notice = "lua command: invalid request"
		return nil, "", false
	}
	if err := call.Validate(); err != nil {
		a.notice = "lua command: " + err.Error()
		return nil, "", false
	}
	if call.Input != nil && (call.Input.Target != a.pluginInputTarget() || call.Input.Session != a.Session.ID || call.Input.Mode != a.inputMode()) {
		a.notice = "lua command: replay input changed"
		return nil, "", false
	}

	action := "command." + call.Binding.Name
	var definition *plugin.Command
	for _, command := range a.pluginManifest.Commands {
		if command.Name == call.Binding.Name {
			definition = &command
			break
		}
	}
	valid := false
	if call.Binding.Kind == "plugin" {
		valid = definition != nil && definition.Binding() == call.Binding && (!call.Bang || definition.Bang)
	} else {
		_, exists := a.builtinActions()[action]
		valid = exists && definition == nil
	}
	if !valid {
		a.notice = "lua command: destination changed"
		return nil, "", false
	}
	if !a.actionAllowed(action) {
		return nil, "", false
	}
	if call.Binding.Kind == "native" {
		return a.runNativeCommand(call.Binding.Name, call.Argument), action, true
	}

	cmd, err := a.queuePluginRequest(pluginCallbackRequest{Argument: call.Argument, Command: &call})
	if err != nil {
		a.notice = "lua command: " + err.Error()
		return nil, "", false
	}
	return cmd, action, cmd != nil
}
