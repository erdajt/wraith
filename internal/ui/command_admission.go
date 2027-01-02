package ui

import (
	"errors"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/commandline"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/vim"
)

type commandInput uint8

const (
	commandInputNone commandInput = iota
	commandInputPrompt
	commandInputColon
)

type preparedCommand struct {
	parsed  commandline.Command
	typed   string
	entry   plugin.CommandEntry
	origin  string
	bang    bool
	private bool
	direct  bool
}

// prepareCommand resolves one destination and its restrictions without changing input or history.
func (a *App) prepareCommand(parsed commandline.Command, origin string, source commandInput) (preparedCommand, bool) {
	typed := strings.TrimSpace("/" + parsed.Name + " " + strings.TrimSpace(parsed.Argument))
	prepared := preparedCommand{parsed: parsed, typed: typed, origin: origin}
	if strings.HasPrefix(parsed.Name, "/") || strings.HasPrefix(parsed.Name, ":") {
		a.notice = "unknown command · /help"
		return prepared, false
	}
	entry, bang, err := a.resolvePluginCommand(parsed.Name)
	if errors.Is(err, plugin.ErrUnknownCommand) && origin == "slash" && source == commandInputPrompt {
		if direct, offered, found := a.directCommand(parsed.Name); found {
			parsed.Name, parsed.Argument = direct.Binding.Name, strings.TrimSuffix(parsed.Name+" "+parsed.Argument, " ")
			prepared.parsed, prepared.direct, entry, err = parsed, true, direct, nil
			prepared.private = !offered
		}
	}
	if err != nil {
		a.notice = err.Error()
		if errors.Is(err, plugin.ErrUnknownCommand) {
			a.notice = "unknown command · /help"
		}
		return prepared, false
	}
	if entry.Binding.Kind == "plugin" {
		fits := commandline.ValidateArgument
		if origin == "prompt" {
			fits = commandline.ValidatePrompt
		}
		if err := fits(parsed.Argument); err != nil {
			a.notice = err.Error()
			return prepared, false
		}
		if a.plugins == nil {
			a.notice = "lua: command runtime is unavailable"
			return prepared, false
		}
		if a.pluginDepth >= 8 {
			a.notice = errPluginChain.Error()
			return prepared, false
		}
	}
	called := parsed.Name
	if prepared.direct {
		called, _, _ = strings.Cut(parsed.Argument, " ")
	}
	if entry.Own && !a.atHome(called) {
		return prepared, false
	}
	guarded := source != commandInputNone || entry.Binding.Kind == "plugin"
	if entry.Binding.Kind == "native" {
		switch entry.Binding.Name {
		case "q", "q!", "qa", "qa!", "wq", "w", "w!":
			guarded = true
		}
	}
	if guarded && !a.actionAllowed("command."+entry.Binding.LookupName) || entry.Binding.Kind == "native" && !a.nativeCommandAllowed(entry.Binding.Name) {
		return prepared, false
	}

	prepared.entry, prepared.bang = entry, bang
	prepared.private = prepared.private || origin == "prompt" || entry.Private || commandPrivate(parsed.Name, parsed.Argument) || commandPrivate(entry.Binding.Name, parsed.Argument)
	return prepared, true
}

// directCommand finds the command that takes a line of the prompt no command has the first word of, and whether it offers
// that word. any other may be a command typed wrong, with what must not be kept behind it.
func (a *App) directCommand(name string) (command plugin.CommandEntry, offered, found bool) {
	words := strings.Fields(name)
	if len(words) == 0 {
		return command, false, false
	}
	if _, _, err := a.resolvePluginCommand(words[0]); !errors.Is(err, plugin.ErrUnknownCommand) {
		return command, false, false
	}
	command, found = a.pluginManifest.DirectCommand()
	offered = slices.ContainsFunc(command.Choices, func(choice plugin.CommandChoice) bool { return choice.Text == words[0] })
	return command, offered, found && (offered || !command.Own || a.home == nil)
}

// directEntry is the command that takes such lines in the conversation on screen.
func (a *App) directEntry() (plugin.CommandEntry, bool) {
	command, found := a.pluginManifest.DirectCommand()
	if !found || command.Own && a.home != nil {
		return plugin.CommandEntry{}, false
	}
	return command, true
}

// submitCommand runs a line that was typed as a command.
func (a *App) submitCommand(line string, source commandInput) tea.Cmd {
	origin := "action"
	switch submitted := strings.TrimLeft(line, " \t"); {
	case strings.HasPrefix(submitted, "/"):
		origin = "slash"
	case strings.HasPrefix(submitted, ":"):
		origin = "colon"
	}
	return a.submitParsed(commandline.Parse(line), origin, source)
}

// submitParsed consumes only its originating input after synchronous admission succeeds.
func (a *App) submitParsed(parsed commandline.Command, origin string, source commandInput) tea.Cmd {
	prepared, valid := a.prepareCommand(parsed, origin, source)
	if !valid {
		return nil
	}
	next := App{
		Config: a.Config, conversation: a.conversation, shown: a.shown, home: a.home, background: a.background, connected: a.connected, Directory: a.Directory, Prompt: a.Prompt, plugins: a.plugins,
		conversationView: a.conversationView, windows: a.windows, windowTree: a.windowTree, windowID: a.windowID,
		surfaceBuffers: a.surfaceBuffers, surfaceWindows: a.surfaceWindows, surfaceRegions: a.surfaceRegions,
		statusValues: a.statusValues, width: a.width, height: a.height, shells: a.shells, focus: a.focus,
		command: a.command, commandMode: a.commandMode, searchMode: a.searchMode,
		inputIndex: a.inputIndex, completionIndex: a.completionIndex, completionQuery: a.completionQuery,
		keyPending: a.keyPending, keyPendingScope: a.keyPendingScope, keyPendingDefault: a.keyPendingDefault,
	}
	switch source {
	case commandInputPrompt:
		next.Prompt = vim.New()
		next.inputIndex, next.completionIndex, next.completionQuery = -1, 0, ""
	case commandInputColon:
		next.command, next.commandMode = "", false
	}

	var command tea.Cmd
	var deltas []plugin.SurfaceDelta
	if prepared.entry.Binding.Kind == "plugin" {
		projections, err := next.prepareCommandProjections()
		if err != nil {
			a.notice = "lua: " + err.Error()
			return nil
		}
		call := plugin.CommandCall{
			Binding: prepared.entry.Binding, Argument: prepared.parsed.Argument, TypedName: prepared.parsed.Name,
			Origin: prepared.origin, SourceOrigin: prepared.origin, Bang: prepared.bang, Direct: prepared.direct,
		}
		target := next.pluginTargetFor(a.inputReader())
		snapshot := next.pluginSnapshotState(call.Argument, "", nil, target)
		m := pluginResultMsg{
			Runtime: a.plugins, Owner: next.keyOwner(), Draft: next.Prompt.String(), Target: target,
			Digest: configDigest(a.Config), Keys: keymapDigest(a.Config), Depth: a.pluginDepth + 1, Invocation: a.pluginInvocation,
		}
		if source == commandInputPrompt {
			m.Typed = a.Prompt.String()
		}
		var result <-chan plugin.Result
		result, deltas, err = a.plugins.SubmitCommandPrepared(call, snapshot, a.Config, m.Invocation, projections)
		if err != nil {
			a.notice = "lua: " + err.Error()
			return nil
		}
		command = a.waitPluginResult(result, m)
	}

	switch source {
	case commandInputPrompt:
		if prepared.private {
			a.macros.Forget(a.Prompt)
		}
		a.Prompt = next.Prompt
		a.inputIndex, a.completionIndex, a.completionQuery = next.inputIndex, next.completionIndex, next.completionQuery
	case commandInputColon:
		a.command, a.commandMode = next.command, next.commandMode
	}
	if prepared.entry.Binding.Kind == "plugin" {
		for _, delta := range deltas {
			a.applySurfaceDelta(delta, true)
		}
		a.nativeProjection = &nativeProjection{
			runtime: a.plugins, session: a.Session.ID, prompt: a.Prompt.String(), partial: a.partial,
			messages: slices.Clone(a.Session.Messages), ready: true,
		}
	}
	if !prepared.private {
		a.rememberInput(prepared.typed)
	}
	if prepared.entry.Binding.Kind == "native" {
		return a.runNativeCommand(prepared.entry.Binding.Name, prepared.parsed.Argument)
	}
	return command
}
