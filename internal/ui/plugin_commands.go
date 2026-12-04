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
