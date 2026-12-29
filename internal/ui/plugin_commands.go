package ui

import (
	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/commandline"
	"github.com/erdajt/wraith/internal/plugin"
)

// resolvePluginCommand keeps exact native and literal names ahead of optional bang dispatch.
func (a *App) resolvePluginCommand(name string) (plugin.CommandEntry, bool, error) {
	return a.pluginManifest.ResolveCommand(name)
}

// callPluginCommand captures one definition and its original input metadata before queuing.
func (a *App) callPluginCommand(command plugin.CommandEntry, argument, typed, origin string, bang bool) tea.Cmd {
	if err := commandline.ValidateArgument(argument); err != nil {
		a.notice = err.Error()
		return nil
	}
	if command.Own && !a.atHome(typed) {
		return nil
	}
	call := plugin.CommandCall{Binding: command.Binding, Argument: argument, TypedName: typed, Origin: origin, SourceOrigin: origin, Bang: bang}
	if a.plugins == nil {
		a.notice = "lua: command runtime is unavailable"
		return nil
	}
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

	action := "command." + call.Binding.LookupName
	entry, found := a.pluginManifest.LookupCommand(call.Binding.LookupName)
	valid := found && entry.Binding == call.Binding && (!call.Bang || entry.Bang)
	if !valid {
		a.notice = "lua command: destination changed"
		return nil, "", false
	}
	if !a.actionAllowed(action) {
		return nil, "", false
	}
	if call.Binding.Kind == "native" {
		if !a.nativeCommandAllowed(call.Binding.Name) {
			return nil, "", false
		}
		return a.runNativeCommand(call.Binding.Name, call.Argument), action, true
	}

	if entry.Own && !a.atHome(call.TypedName) {
		return nil, "", false
	}
	if a.plugins == nil {
		a.notice = "lua command: runtime is unavailable"
		return nil, "", false
	}
	cmd, err := a.queuePluginRequest(pluginCallbackRequest{Argument: call.Argument, Command: &call})
	if err != nil {
		a.notice = "lua command: " + err.Error()
		return nil, "", false
	}
	return cmd, action, cmd != nil
}
