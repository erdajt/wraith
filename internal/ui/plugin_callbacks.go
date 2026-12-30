package ui

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/config"
	"github.com/erdajt/wraith/internal/editor"
	"github.com/erdajt/wraith/internal/keymap"
	"github.com/erdajt/wraith/internal/plugin"
)

type pluginResultMsg struct {
	Invocation       string
	Parent           *pluginResultMsg
	Scheduled        []string
	PendingSchedules []string
	Runtime          *plugin.Runtime
	Resource         *plugin.ResourceEvent
	Explicit         bool
	LeaseOwner       string
	Lease            string
	ResumeOwned      bool
	Keys             [32]byte
	Owner, Draft     string
	Digest           [32]byte
	Target           [32]byte
	Depth            int
	Event            string
	Order            uint64
	Drew             bool
	Answers          *packageDialog
	Back             func()
	Edit             *editor.File
	Result           plugin.Result
}

type pluginCallbackRequest struct {
	Callback, Event, Argument string
	Data                      any
	Match                     *string
	Listeners                 []string
	Command                   *plugin.CommandCall
}

// configDigest identifies the settings a callback ran under; key mappings have their own digest, and nothing of the
// workspace depends on the settings of packages.
func configDigest(c config.Config) [32]byte {
	c.Keymaps, c.Packages = nil, nil
	data, _ := json.Marshal(c)
	return sha256.Sum256(data)
}

// keymapDigest isolates registry conflicts from unrelated settings and input changes.
func keymapDigest(c config.Config) [32]byte {
	data, _ := json.Marshal(append([]keymap.Binding{}, c.Keymaps...))
	return sha256.Sum256(data)
}

// callPlugin captures bounded workspace state and queues work without blocking rendering.
func (a *App) callPlugin(callback, event, argument string) tea.Cmd {
	return a.callPluginData(callback, event, argument, nil, nil)
}

// callPluginData includes detached event data while retaining the callback's input ownership.
func (a *App) callPluginData(callback, event, argument string, data any, match *string, listeners ...[]string) tea.Cmd {
	cmd, err := a.queuePluginData(callback, event, argument, data, match, listeners...)
	if err != nil {
		a.notice = err.Error()
		if a.pluginDepth < 8 {
			a.notice = "lua: " + a.notice
		}
	}
	return cmd
}

// queuePluginData lets persistent event sources retain their latest state under queue pressure.
func (a *App) queuePluginData(callback, event, argument string, data any, match *string, listeners ...[]string) (tea.Cmd, error) {
	request := pluginCallbackRequest{Callback: callback, Event: event, Argument: argument, Data: data, Match: match}
	if len(listeners) > 0 {
		request.Listeners = append([]string{}, listeners[0]...)
	}
	return a.queuePluginRequest(request)
}

// queuePluginRequest retains input ownership across ordinary and typed callback dispatch.
func (a *App) queuePluginRequest(request pluginCallbackRequest) (tea.Cmd, error) {
	if a.plugins == nil || request.Event != "" && !slices.Contains(a.pluginManifest.Events, request.Event) {
		return nil, nil
	}
	if a.pluginDepth >= 8 {
		return nil, errors.New("plugin callback chain limit reached")
	}
	snapshot := a.pluginSnapshot(request.Argument, request.Event, request.Data)
	if request.Event != "" && request.Match != nil {
		snapshot["match"] = *request.Match
	}
	m := pluginResultMsg{Runtime: a.plugins, Owner: a.keyOwner(), Draft: a.Prompt.String(), Digest: configDigest(a.Config), Target: a.pluginTarget(), Keys: keymapDigest(a.Config), Depth: a.pluginDepth + 1}
	a.pluginOrder++
	m.Event, m.Order = request.Event, a.pluginOrder
	var result <-chan plugin.Result
	var err error
	m.Invocation = a.pluginInvocation
	if request.Command != nil {
		result, err = a.plugins.SubmitCommand(*request.Command, snapshot, a.Config, m.Invocation)
	} else if request.Listeners != nil {
		result, err = a.plugins.SubmitEvent(request.Event, request.Listeners, snapshot, a.Config, m.Invocation)
	} else if m.Invocation != "" {
		result, err = a.plugins.SubmitWithinInvocation(m.Invocation, request.Callback, request.Event, snapshot, a.Config)
	} else {
		result, err = a.plugins.Submit(request.Callback, request.Event, snapshot, a.Config)
	}
	if err != nil {
		return nil, err
	}
	return a.waitPluginResult(result, m), nil
}

// waitPluginResult returns one accepted callback result while observing workspace cancellation.
func (a *App) waitPluginResult(result <-chan plugin.Result, m pluginResultMsg) tea.Cmd {
	return func() tea.Msg {
		select {
		case m.Result = <-result:
			return m
		case <-m.Runtime.Done():
			return nil
		case <-a.done:
			return nil
		}
	}
}

// applyPluginResult rejects stale targets and routes effects through ordinary workspace guards.
func (a *App) applyPluginResult(m pluginResultMsg) (command tea.Cmd) {
	transferred := false
	previousInvocation := a.pluginInvocation
	defer func() { a.pluginInvocation = previousInvocation }()
	if m.Invocation == "" {
		m.Invocation = m.Result.Invocation
	}
	a.pluginInvocation = m.Invocation
	m.Result.Effects = slices.Clone(m.Result.Effects)
	if m.Answers != nil && m.Back == nil {
		owned := a.pluginOwns(m)
		if m.Back = a.aside(m.Answers); owned {
			m.Owner, m.Target = a.keyOwner(), a.pluginTarget()
		}
	}
	previousNotice := a.notice
	m.Explicit = m.Explicit || onlySays(m.Result.Effects)
	for _, effect := range m.Result.Effects {
		m.Explicit = m.Explicit || opensConversation(effect) || effect.Name == "surface.apply" || effect.Name == "dialog.open" || effect.Name == "workspace.query" || effect.Name == "workspace.cancel"
	}
	background := m.Invocation != "" || m.Event != "" || m.Explicit || m.Resource != nil || m.Lease != ""
	defer func() {
		if m.Result.Revision != 0 {
			_ = m.Runtime.Acknowledge(m.Result.Revision, false)
		}
		if !transferred {
			for stopped := &m; stopped != nil; stopped = stopped.Parent {
				a.noteEventOrder(*stopped)
				a.closeAnswered(stopped.Answers)
			}
			a.missedEdit(&m, previousNotice)
			if m.Invocation != "" {
				err := m.Result.Err
				if err == nil {
					err = errors.New("extension callback effects were discarded")
				}
				m.Runtime.AbortInvocation(m.Invocation, err)
			}
			discardPluginSchedules(m)
			discardPluginResources(m)
			discardPluginSurfaces(m)
			if next := remainingPluginSchedules(m); len(next.IDs) > 0 {
				command = tea.Sequence(command, func() tea.Msg { return next })
			}
		}
	}()
	if m.Runtime != a.plugins || m.Invocation == "" && m.Parent == nil && m.Result.Err == nil && len(m.Result.Effects) == 0 && len(m.Scheduled) == 0 && len(m.PendingSchedules) == 0 && m.Result.Manifest == nil {
		if m.Runtime == a.plugins {
			m.tookEdit()
		}
		return nil
	}
	if m.Invocation != "" && !m.Runtime.InvocationValid(m.Invocation) {
		return nil
	}
	if !background && !a.pluginOwns(m) || m.Resource != nil && !m.Runtime.ResourceValid(*m.Resource) || m.Lease != "" && !m.Runtime.Surfaces().OwnerValid(m.LeaseOwner, m.Lease) {
		a.notice = "lua callback discarded after workspace changed"
		return nil
	}
	if m.Result.Err != nil {
		a.notice = fmt.Sprintf("lua: %v", m.Result.Err)
		return nil
	}
	for _, effect := range m.Result.Effects {
		if effect.Lease != "" && !m.Runtime.Surfaces().OwnerValid(effect.Owner, effect.Lease) {
			a.notice = "lua callback discarded after its plugin unloaded"
			return nil
		}
	}
	if m.Result.Manifest != nil {
		if background && keymapDigest(config.Config{Keymaps: m.Result.Base}) != keymapDigest(a.Config) {
			a.notice = "lua registrations discarded after keymaps changed"
			return nil
		}
		owned := a.pluginOwns(m)
		if err := a.installPluginRegistry(m); err != nil {
			a.notice = "lua registrations unchanged: " + err.Error()
			return nil
		}
		m.Result.Manifest, m.Result.Revision = nil, 0
		if owned {
			m.Digest = configDigest(a.Config)
		}
		m.Keys = keymapDigest(a.Config)
	}
	m.Drew = m.Drew || len(m.Result.Effects) > 0
	for i, effect := range m.Result.Effects {
		if effect.Lease != "" && !m.Runtime.Surfaces().OwnerValid(effect.Owner, effect.Lease) {
			a.notice = "lua callback discarded after its plugin unloaded"
			return nil
		}
		invocation := effect.Invocation
		if invocation == "" {
			invocation = m.Invocation
		}
		if invocation != "" && !m.Runtime.InvocationValid(invocation) {
			return nil
		}
		if effect.Name == "invocation.reply" {
			reply, ok := effect.Data.(plugin.InvocationEffect)
			if !ok || reply.ID != invocation {
				a.notice = "lua invocation: invalid reply"
				return nil
			}
			if err := m.Runtime.CommitInvocation(reply); err != nil {
				a.notice = "lua invocation: " + err.Error()
				return nil
			}
			if reply.Kind == "finish" {
				m.answeredWithEdit(m.Result.Effects[i+1:])
			}
			continue
		}
		if effect.Name == "conversation.run" {
			request, _ := effect.Data.(plugin.ConversationRequest)
			cmd, err := a.runConversation(m.Runtime, invocation, request)
			if err != nil {
				m.Result.Err = err
				return nil
			}
			m.Result.Effects = m.Result.Effects[i+1:]
			transferred = true
			return tea.Batch(cmd, func() tea.Msg { return m })
		}
		if effect.Name == "tool.meanwhile" {
			if answer, ok := effect.Data.(plugin.Meanwhile); ok {
				a.answerMeanwhile(effect.Argument, answer)
			}
			continue
		}
		if effect.Name == "setting" {
			if change, ok := effect.Data.(plugin.SettingChange); ok {
				if err := a.changeSetting(effect.Argument, change); err != nil {
					a.notice = effect.Argument + " is not saved: " + err.Error()
				}
			}
			continue
		}
		if effect.Name == "conversation.stop" {
			a.stopNamed(effect.Argument)
			continue
		}
		owned := a.pluginOwns(m)
		if background && !owned && !opensConversation(effect) {
			switch effect.Name {
			case "notify", "event.emit", "event.dispatch", "schedule.callback", "resource.activate", "resource.release", "surface.apply", "dialog.open", "workspace.query", "workspace.cancel", "status.set", "status.clear", "standins.refresh", "keymap.replay", "terminal.restart", "terminal.send":
			default:
				a.notice = "lua input effect discarded after workspace changed"
				a.missedEdit(&m, "")
				continue
			}
		}
		if effect.Name == "workspace.query" {
			query, ok := effect.Data.(plugin.WorkspaceQuery)
			if !ok {
				a.notice = "lua workspace: invalid query"
				return nil
			}
			cmd := a.startWorkspaceQuery(m.Runtime, query)
			m.Result.Effects = m.Result.Effects[i+1:]
			transferred = true
			rest := func() tea.Msg { return m }
			if query.Kind == editKind {
				return tea.Sequence(rest, cmd)
			}
			return tea.Batch(cmd, rest)
		}
		if effect.Name == "status.set" || effect.Name == "status.clear" {
			a.publishStatus(m.Runtime, effect)
			continue
		}
		if effect.Name == "standins.refresh" {
			a.refreshValues()
			continue
		}
		if effect.Name == "workspace.cancel" {
			a.cancelWorkspaceQuery(m.Runtime, effect.Owner, effect.Lease, effect.Argument)
			continue
		}
		if effect.Name == "surface.apply" {
			mutation, ok := effect.Data.(plugin.SurfaceMutation)
			if !ok {
				a.notice = "lua surface: invalid mutation"
				return nil
			}
			if err := a.applySurfaceMutation(m.Runtime, mutation); err != nil {
				a.notice = "lua surface: " + err.Error()
				return nil
			}
			m.Result.Effects[i].Name = ""
			if owned {
				m.Owner, m.Draft, m.Digest, m.Target = a.keyOwner(), a.Prompt.String(), configDigest(a.Config), a.pluginTarget()
			}
			continue
		}
		if effect.Name == "dialog.open" {
			spec, ok := effect.Data.(plugin.Dialog)
			if !ok {
				a.notice = "lua dialog: invalid request"
				return nil
			}
			if m.Back != nil {
				m.Back()
			}
			cmd := a.openPluginDialog(m.Runtime, spec)
			m.Result.Effects = m.Result.Effects[i+1:]
			if owned {
				m.Owner, m.Draft, m.Digest, m.Target = a.keyOwner(), a.Prompt.String(), configDigest(a.Config), a.pluginTarget()
			}
			transferred = true
			return tea.Sequence(cmd, func() tea.Msg { return m })
		}
		if effect.Name == "resource.activate" {
			if err := m.Runtime.Activate([]string{effect.Argument}); err != nil {
				a.notice = "lua service: " + err.Error()
				return nil
			}
			m.Result.Effects[i].Name = ""
			continue
		}
		if effect.Name == "resource.release" {
			m.Runtime.DiscardResources([]string{effect.Argument})
			for current := &m; current != nil; current = current.Parent {
				if current.Resource != nil && current.Resource.ID == effect.Argument {
					current.Resource = nil
					current.Explicit, current.LeaseOwner, current.Lease = true, effect.Owner, effect.Lease
				}
			}
			continue
		}
		if effect.Name == "schedule.callback" {
			m.Scheduled = append(m.Scheduled, effect.Argument)
			continue
		}
		if effect.Name != "keymap.replay" && effect.Name != "command.execute" && !a.actionAllowed(effect.Name) {
			return nil
		}
		var cmd tea.Cmd
		actionName := effect.Name
		switch effect.Name {
		case "command.execute":
			var ok bool
			cmd, actionName, ok = a.executePluginCommand(effect)
			if !ok {
				return nil
			}
		case "keymap.replay":
			var ok bool
			cmd, actionName, ok = a.replayPluginKey(effect)
			if !ok {
				return nil
			}
		case "terminal.restart":
			var fresh bool
			if _, cmd, fresh = a.begun(effect.Argument); !fresh {
				cmd = a.restartShell(effect.Argument)
			}
		case "terminal.send":
			var shell *pane
			shell, cmd, _ = a.begun(effect.Argument)
			text, _ := effect.Data.(string)
			if shell == nil || shell.PTY == nil || shell.Err != "" || shell.PasteID != "" {
				a.notice = "that terminal takes no input now"
				a.missedEdit(&m, "")
			} else if err := shell.PTY.Write([]byte(text)); err != nil {
				a.notice = err.Error()
				a.missedEdit(&m, "")
			}
		case "event.emit":
			cmd = a.callPluginData("", effect.Argument, "", effect.Data, effect.Match)
		case "event.dispatch":
			delivery, ok := effect.Data.(plugin.EventDelivery)
			if !ok {
				a.notice = "lua: invalid targeted event"
				return nil
			}
			cmd = a.callPluginData("", effect.Argument, "", delivery.Data, effect.Match, delivery.Listeners)
		case "notify":
			a.notice = strings.Map(func(r rune) rune {
				if r < 32 || r == 127 {
					return ' '
				}
				return r
			}, ansi.Strip(effect.Argument))
		case "config":
			var err error
			next := *effect.Config
			next.Packages = a.Config.Packages
			cmd, err = a.applyPluginConfig(next)
			if err != nil {
				a.notice = "lua config unchanged: " + err.Error()
				return nil
			}
		default:
			cmd = a.runAction(effect.Name, effect.Argument)
		}
		if background && owned {
			m.Owner, m.Draft, m.Digest, m.Target = a.keyOwner(), a.Prompt.String(), configDigest(a.Config), a.pluginTarget()
		}
		if actionName == "editor.open" && !a.editing {
			return nil
		}
		callback := (effect.Name == "event.emit" || effect.Name == "event.dispatch") && cmd != nil || slices.Contains(a.pluginManifest.Callbacks, actionName)
		if name, command := strings.CutPrefix(actionName, "command."); command {
			entry, found := a.pluginManifest.LookupCommand(name)
			callback = callback || found && entry.Binding.Kind == "plugin"
		}
		if callback {
			if cmd == nil {
				return nil
			}
			m.Result.Effects = m.Result.Effects[i+1:]
			m.ResumeOwned = owned
			keys := keymapDigest(a.Config)
			transferred = true
			return func() tea.Msg {
				result := cmd()
				if child, ok := result.(pluginResultMsg); ok {
					child.Parent, child.Back = &m, m.Back
					child.Invocation = m.Invocation
					child.Explicit, child.LeaseOwner, child.Lease = m.Explicit, m.LeaseOwner, m.Lease
					if m.Resource != nil {
						child.Resource, child.Keys = m.Resource, keys
					}
					return child
				}
				if m.Invocation != "" {
					m.Runtime.AbortInvocation(m.Invocation, errors.New("extension callback chain ended without a result"))
				}
				discardPluginSchedules(m)
				discardPluginResources(m)
				discardPluginSurfaces(m)
				if result == nil {
					return pluginChainEndedMsg{m}
				}
				return result
			}
		}
		if cmd != nil {
			if i+1 < len(m.Result.Effects) || m.Parent != nil || len(m.Scheduled) > 0 || len(m.PendingSchedules) > 0 {
				m.Result.Effects = m.Result.Effects[i+1:]
				if !background || owned {
					m.Owner, m.Draft, m.Digest, m.Target = a.keyOwner(), a.Prompt.String(), configDigest(a.Config), a.pluginTarget()
				}
				transferred = true
				if a.editing {
					a.editorDeferred = append(a.editorDeferred, m)
					return cmd
				}
				return tea.Sequence(cmd, func() tea.Msg { return m })
			}
			m.tookEdit()
			return cmd
		}
	}
	m.tookEdit()
	a.noteEventOrder(m)
	a.closeAnswered(m.Answers)
	if m.Parent != nil {
		next := *m.Parent
		next.Scheduled = append(slices.Clone(next.Scheduled), m.Scheduled...)
		if !background || next.ResumeOwned && a.pluginOwns(m) {
			next.Owner, next.Draft, next.Digest, next.Target = a.keyOwner(), a.Prompt.String(), configDigest(a.Config), a.pluginTarget()
		}
		transferred = true
		return func() tea.Msg { return next }
	}
	transferred = true
	scheduled := append(slices.Clone(m.PendingSchedules), m.Scheduled...)
	if len(scheduled) > 0 {
		return func() tea.Msg { return pluginScheduledMsg{Runtime: m.Runtime, IDs: scheduled} }
	}
	return nil
}

// pluginOwns checks whether a callback still refers to the current workspace state.
func (a *App) pluginOwns(m pluginResultMsg) bool {
	return m.Runtime == a.plugins && m.Owner == a.keyOwner() && m.Draft == a.Prompt.String() && m.Digest == configDigest(a.Config) && m.Target == a.pluginTarget()
}

// pluginTarget binds deferred operations to the selected message and navigation state.
func (a *App) pluginTarget() [32]byte {
	return a.pluginTargetFor(a.inputReader())
}

// onlySays reports whether a callback has nothing but words for the user, which hold whatever changed meanwhile.
func onlySays(effects []plugin.Effect) bool {
	return len(effects) > 0 && !slices.ContainsFunc(effects, func(effect plugin.Effect) bool { return effect.Name != "notify" })
}

// opensConversation reports whether an effect goes to a conversation by its id. it acts on nothing that is on screen, so
// a reply that arrives while the callback runs does not take the user's key away.
func opensConversation(effect plugin.Effect) bool {
	call, runs := effect.Data.(plugin.CommandCall)
	return runs && call.Binding.Kind == "native" && call.Binding.Name == "resume" && call.Argument != ""
}

// pluginTargetFor preserves reader identity when previewing a detached navigation change.
func (a *App) pluginTargetFor(identity *reader) [32]byte {
	var message any
	if a.selected >= 0 && a.selected < len(a.Session.Messages) {
		message = a.Session.Messages[a.selected]
	}
	var readerDigest [32]byte
	if view := a.focusedSurfaceView(); view != nil && a.inputReader() == view.reader && a.surfaceBuffers[view.window.BufferID].Job != "" {
		readerDigest = sha256.Sum256(fmt.Appendf(nil, "%s %d %d", view.window.BufferID, view.revision, a.outputs[view.window.BufferID].version()))
	} else if reader := a.inputReader(); reader != nil {
		readerDigest = sha256.Sum256([]byte(reader.Buffer.String()))
	}
	if a.onScreen() && a.inspection != nil {
		data, _ := json.Marshal([]any{fmt.Sprintf("%p", identity), readerDigest, a.inputMode(), a.inputSnapshot()})
		return sha256.Sum256(data)
	}
	cursor, column := a.chatCursor, a.chatColumn
	if a.follow {
		cursor, column = -1, 0
	}
	data, _ := json.Marshal([]any{fmt.Sprintf("%p", identity), readerDigest, a.selected, cursor, column, a.visualMode, a.inputMode(), a.inputSnapshot(), message})
	return sha256.Sum256(data)
}
