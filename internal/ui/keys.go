package ui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

// keyDefault routes unmatched input to the focused vim editor, picker or terminal.
func (a *App) keyDefault(k tea.KeyMsg) tea.Cmd {
	key := k.String()
	if key != "y" {
		a.mouseSelection = nil
	}
	if a.onScreen() && a.inspection != nil {
		return a.previewKey(a.inspection, k)
	}
	if a.pluginDialog != nil {
		return a.pluginDialogKey(k)
	}
	if a.popup == nil && a.shellFocused() {
		return a.terminalKey(k)
	}
	if view := a.focusedSurfaceView(); a.popup == nil && view != nil && !a.commandMode {
		b := view.reader.Buffer
		if b.Mode == "normal" && b.Pending == "" && (key == a.Config.Leader || a.Config.Leader == "space" && key == " ") {
			a.openLeader("")
			return nil
		}
		if key == ":" && opensCommands(b) {
			a.openCommandLine(b)
			return nil
		}
		if b.Mode == "normal" && b.Pending == "" && key == "q" {
			b.Count = ""
			if a.macros.Stop() {
				return nil
			}
			return a.closeWorkspace(closeRequest{})
		}
		return a.pluginBufferKey(k)
	}
	if key == a.Config.Keys["quit"] || (key == "q" && a.chatMotionPending == "" && a.Prompt.Pending == "" && a.popup == nil && !a.commandMode && !a.searchMode && ((a.focus == "chat" && a.visualMode == "") || (a.focus == "prompt" && a.Prompt.Mode == "normal"))) {
		if key == "q" {
			a.chatCount, a.Prompt.Count = "", ""
			if a.macros.Stop() {
				return nil
			}
			return a.runAction("window.close", "")
		}
		return a.quit()
	}

	if a.popup != nil {
		return a.menuKey(k)
	}

	if a.chatMotionPending == "" && a.Prompt.Pending == "" && !a.commandMode && !a.searchMode && (a.focus == "chat" || a.Prompt.Mode == "normal") && (key == a.Config.Leader || a.Config.Leader == "space" && key == " ") {
		a.openLeader("")
		return nil
	}

	if a.commandMode || a.searchMode {
		return a.commandKey(k)
	}

	if a.inputIndex >= 0 && a.historyKey(k) {
		return nil
	}
	if cmd, handled := a.completionKey(k); handled {
		return cmd
	}
	if a.historyKey(k) {
		return nil
	}

	if key == ":" && a.chatMotionPending == "" && (a.focus == "chat" && a.Prompt.Pending == "" || a.focus != "chat" && opensCommands(a.Prompt)) {
		if a.chatCount = ""; a.focus == "chat" {
			a.openCommandLine(nil)
		} else {
			a.openCommandLine(a.Prompt)
		}
		return nil
	}

	if a.focus == "chat" {
		return a.chatKey(k)
	}

	return a.promptInput(k)
}

// promptInput applies native editing and clipboard changes without submitting the draft.
func (a *App) promptInput(k tea.KeyMsg) tea.Cmd {
	a.mouseSelection = nil
	key := k.String()
	text := ""
	if k.Type == tea.KeyRunes || k.Type == tea.KeySpace {
		text = string(k.Runes)
	}
	if turnsPage(key) && a.Prompt.Mode != "insert" && a.Prompt.Mode != "search" {
		key = pageStep(a.Prompt, key, a.geometry().input.height)
	}
	return a.promptKey(key, text)
}

// promptKey applies one key to the draft and copies what it yanks.
func (a *App) promptKey(key, text string) tea.Cmd {
	a.promptScroll, a.inputIndex = promptScroll{}, -1
	a.macros.Key(a.Prompt, key, text)
	if a.Prompt.Notice != "" {
		a.notice = a.Prompt.Notice
	}
	if a.Prompt.Yanked && len(a.Prompt.Register) > 0 {
		return a.copyYanked(a.Prompt)
	}

	a.completionQuery = strings.TrimPrefix(a.Prompt.String(), "/")
	a.completionIndex = 0
	return nil
}
