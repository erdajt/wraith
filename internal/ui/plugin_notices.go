package ui

import (
	"regexp"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/plugin"
)

type pluginNoticeMsg struct {
	Runtime *plugin.Runtime
	Text    string
}

// a file of lua where it failed, with the directories before its own.
var scriptPlace = regexp.MustCompile(`@?/[^\s:]*/([^/\s:]+/[^/\s:]+\.lua:\d+)`)

// scriptFault is a failure of lua for the one line of a notice: without its traceback, and each file by its name and folder.
func scriptFault(text string) string {
	text, _, _ = strings.Cut(text, "\nstack traceback:")
	return scriptPlace.ReplaceAllString(text, "$1")
}

// watchPluginNotices waits outside the ui for cleanup failures, including retired configurations.
func (a *App) watchPluginNotices(runtime *plugin.Runtime) tea.Cmd {
	if runtime == nil {
		return nil
	}
	return func() tea.Msg {
		select {
		case text, ok := <-runtime.Notices():
			if ok {
				return pluginNoticeMsg{Runtime: runtime, Text: text}
			}
		case <-a.done:
		}
		return nil
	}
}

// applyPluginNotice labels retired configurations and keeps terminal controls out of diagnostics.
func (a *App) applyPluginNotice(m pluginNoticeMsg) tea.Cmd {
	origin := "lua: "
	if m.Runtime != a.plugins {
		origin = "lua: previous configuration cleanup: "
	}
	a.notice = origin + strings.ReplaceAll(clean(scriptFault(m.Text)), "\n", " ")
	return a.watchPluginNotices(m.Runtime)
}
