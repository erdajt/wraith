package ui

import (
	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/plugin"
)

// pluginScheduledMsg runs callbacks one after another. Follows is the event whose observer left them its work.
type pluginScheduledMsg struct {
	Runtime *plugin.Runtime
	IDs     []string
	Follows string
}

// runPluginSchedule captures fresh workspace state after the preceding callback's effects finish.
// nothing the user did started a deferred callback, so what it registers stays when the workspace moves on meanwhile.
func (a *App) runPluginSchedule(m pluginScheduledMsg) tea.Cmd {
	if len(m.IDs) == 0 {
		return nil
	}
	if m.Runtime != a.plugins {
		m.Runtime.DiscardScheduled(m.IDs)
		return nil
	}
	cmd := a.callPlugin(m.IDs[0], "", "")
	if cmd == nil {
		m.Runtime.DiscardScheduled(m.IDs[:1])
		a.announceAgain(m.Follows)
		m.IDs = m.IDs[1:]
		return func() tea.Msg { return m }
	}
	return func() tea.Msg {
		if result, ok := cmd().(pluginResultMsg); ok {
			result.Explicit = true
			result.PendingSchedules, result.Follows = m.IDs[1:], m.Follows
			return result
		}
		m.Runtime.DiscardScheduled(m.IDs[:1])
		return pluginScheduledMsg{Runtime: m.Runtime, IDs: m.IDs[1:], Follows: m.Follows}
	}
}

// pluginChainEndedMsg says that a callback another one started came to nothing, as when the extensions were closed.
type pluginChainEndedMsg struct{ last pluginResultMsg }

// remainingPluginSchedules keeps already queued siblings independent of one callback's failure.
func remainingPluginSchedules(m pluginResultMsg) pluginScheduledMsg {
	for current := &m; current != nil; current = current.Parent {
		if len(current.PendingSchedules) > 0 {
			return pluginScheduledMsg{Runtime: current.Runtime, IDs: current.PendingSchedules, Follows: current.Follows}
		}
	}
	return pluginScheduledMsg{}
}

// discardPluginSchedules releases deferred callbacks when any part of their effect chain stops.
func discardPluginSchedules(m pluginResultMsg) {
	for current := &m; current != nil; current = current.Parent {
		ids := append([]string(nil), current.Scheduled...)
		for _, effect := range current.Result.Effects {
			if effect.Name == "schedule.callback" || effect.Name == "dialog.open" || effect.Name == "workspace.query" {
				ids = append(ids, effect.Argument)
			}
		}
		if current.Runtime != nil && len(ids) > 0 {
			current.Runtime.DiscardScheduled(ids)
		}
	}
}

// announceReady tells extensions the workspace is up; early typing must not undo what they set up in answer.
func (a *App) announceReady() tea.Cmd {
	cmd := a.callPlugin("", "ready", "")
	if cmd == nil {
		return nil
	}
	return func() tea.Msg {
		result, ok := cmd().(pluginResultMsg)
		if !ok {
			return nil
		}
		result.Explicit = true
		return result
	}
}
