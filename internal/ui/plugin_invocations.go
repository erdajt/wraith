package ui

import (
	"errors"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/plugin"
)

type pluginInvocationMsg struct {
	Runtime *plugin.Runtime
	Start   plugin.InvocationStart
}

type pluginInvocationResultMsg struct{ Result pluginResultMsg }
type pluginInvocationDiscardMsg pluginInvocationMsg

// watchPluginInvocations waits for worker requests without entering the Lua actor.
func (a *App) watchPluginInvocations(runtime *plugin.Runtime) tea.Cmd {
	if runtime == nil {
		return nil
	}
	return func() tea.Msg {
		select {
		case start, ok := <-runtime.InvocationStarts():
			if ok {
				return pluginInvocationMsg{runtime, start}
			}
		case <-runtime.Done():
		case <-a.done:
		}
		return nil
	}
}

// callPluginInvocation submits typed invocation and cleanup notices with the current workspace snapshot.
func (a *App) callPluginInvocation(m pluginInvocationMsg) tea.Cmd {
	if m.Runtime == nil {
		return nil
	}
	if m.Runtime != a.plugins {
		if m.Start.Delivery == plugin.InvocationCallback {
			m.Runtime.AbortInvocation(m.Start.ID, errors.New("extension runtime changed"))
		}
		return nil
	}
	switch m.Start.Delivery {
	case plugin.InvocationCallback:
		if !m.Runtime.InvocationValid(m.Start.ID) {
			m.Runtime.AbortInvocation(m.Start.ID, errors.New("extension invocation ended"))
			return a.watchPluginInvocations(m.Runtime)
		}
	case plugin.InvocationCleanup:
	default:
		a.notice = "lua invocation: invalid delivery"
		return a.watchPluginInvocations(m.Runtime)
	}

	result, err := m.Runtime.SubmitInvocation(m.Start, a.pluginSnapshot("", "", nil), a.Config)
	if errors.Is(err, plugin.ErrQueueFull) {
		return tea.Tick(10*time.Millisecond, func(time.Time) tea.Msg { return m })
	}
	if err != nil {
		if m.Start.Delivery == plugin.InvocationCleanup {
			a.notice = "lua invocation: " + err.Error()
			return a.discardPluginInvocation(pluginInvocationDiscardMsg(m))
		}
		m.Runtime.AbortInvocation(m.Start.ID, err)
		return a.watchPluginInvocations(m.Runtime)
	}
	pending := pluginResultMsg{
		Runtime: m.Runtime,
		Owner:   a.keyOwner(), Draft: a.Prompt.String(), Digest: configDigest(a.Config),
		Target: a.pluginTarget(), Keys: keymapDigest(a.Config),
	}
	if m.Start.Delivery == plugin.InvocationCallback {
		pending.Invocation, pending.Explicit = m.Start.ID, true
	}
	return func() tea.Msg {
		select {
		case pending.Result = <-result:
			return pluginInvocationResultMsg{pending}
		case <-m.Runtime.Done():
		case <-a.done:
		}
		if m.Start.Delivery == plugin.InvocationCallback {
			m.Runtime.AbortInvocation(m.Start.ID, errors.New("workspace closed"))
		}
		return nil
	}
}

// discardPluginInvocation retries scalar disposal without executing a rejected cleanup notice.
func (a *App) discardPluginInvocation(m pluginInvocationDiscardMsg) tea.Cmd {
	if m.Runtime == nil || m.Runtime != a.plugins {
		return nil
	}
	err := m.Runtime.DiscardInvocationCleanup(m.Start)
	if errors.Is(err, plugin.ErrQueueFull) {
		return tea.Tick(10*time.Millisecond, func(time.Time) tea.Msg { return m })
	}
	if err != nil {
		a.notice = "lua invocation: " + err.Error()
	}
	return a.watchPluginInvocations(m.Runtime)
}
