package ui

import (
	"strings"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/keymap"
	"github.com/erdajt/wraith/internal/vim"
)

// inputReader returns the focused editor buffer without exposing a live shell.
func (a *App) inputReader() *reader {
	if m := a.previewMenu(); m != nil {
		return m.Preview.readers[m.Preview.active]
	}
	if a.pluginDialog != nil && a.pluginDialog.spec.Kind == "input" {
		return a.pluginDialog.reader
	}
	if a.popup != nil {
		return a.popup.Reader
	}
	if _, shell := a.shell(); shell != nil {
		return nil
	}
	if view := a.focusedSurfaceView(); view != nil {
		return view.reader
	}
	return nil
}

// editorMode distinguishes literal arguments from operators and count-prefixed motions.
func editorMode(mode, pending string) string {
	if pending != "" {
		if pending == "r" || strings.Contains("fFtTia", pending[len(pending)-1:]) {
			return "argument"
		}
		return "operator"
	}
	if strings.HasPrefix(mode, "visual") {
		return "visual"
	}
	return mode
}

// feedInput applies bounded native editing keys without remapping or invoking workspace actions.
func (a *App) feedInput(sequence string) tea.Cmd {
	if !a.inputAvailable() {
		a.notice = noNativeInput
		return nil
	}
	return a.typeInput(sequence)
}

const noNativeInput = "native input requires a prompt, conversation or read-only buffer"

// questionOpen reports whether a package's question about a call has the keys.
func (a *App) questionOpen() bool {
	return a.asking() != nil && !a.editing && a.inputReader() == nil
}

// typeInput applies the native keys a key is mapped to, also in a package's question. what wraith itself asks takes
// none: a package can map keys, and must not turn a refusal into an approval.
func (a *App) typeInput(sequence string) tea.Cmd {
	keys, err := keymap.ParseInput(sequence)
	if err != nil {
		a.notice = "input: " + err.Error()
		return nil
	}
	if !a.questionOpen() && !a.inputAvailable() {
		a.notice = noNativeInput
		return nil
	}

	prepared := make([]tea.KeyMsg, 0, len(keys))
	for _, name := range keys {
		k := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(name)}
		if utf8.RuneCountInString(name) != 1 {
			found := false
			for _, kind := range append([]tea.KeyType{tea.KeyEsc, tea.KeyEnter, tea.KeyTab, tea.KeyBackspace, tea.KeyDelete, tea.KeyUp, tea.KeyDown, tea.KeyLeft, tea.KeyRight, tea.KeyHome, tea.KeyEnd, tea.KeyPgUp, tea.KeyPgDown}, tea.KeyCtrlR, tea.KeyCtrlD, tea.KeyCtrlU, tea.KeyCtrlF, tea.KeyCtrlB) {
				candidate := tea.KeyMsg{Type: kind}
				if candidate.String() == name {
					k, found = candidate, true
					break
				}
			}
			if !found {
				a.notice = "unsupported native input key: " + name
				return nil
			}
		}
		prepared = append(prepared, k)
	}

	owner := a.keyOwner()
	var commands []tea.Cmd
	for _, k := range prepared {
		asked := a.questionOpen()
		if owner != a.keyOwner() || !asked && !a.inputAvailable() {
			break
		}
		if m := a.previewMenu(); m != nil {
			commands = append(commands, a.previewKey(m, k))
		} else if a.pluginDialog != nil {
			commands = append(commands, a.pluginDialogKey(k))
		} else if asked {
			commands = append(commands, a.menuKey(k))
		} else if a.focusedSurfaceView() != nil {
			commands = append(commands, a.pluginBufferKey(k))
		} else if r := a.inputReader(); r != nil {
			text, exit := r.key(k, max(1, a.height-8))
			if exit && k.String() == "esc" {
				r.Buffer.Key("esc", "")
			}
			if text != "" {
				commands = append(commands, a.copyText(text, r.Buffer.Linewise))
			}
		} else if a.focus == "chat" {
			if a.searchMode {
				switch k.String() {
				case "esc":
					a.searchMode = false
				case "enter":
					a.search, a.searchMode = a.command, false
					a.command = ""
					a.findNext(false)
				case "backspace":
					runes := []rune(a.command)
					a.command = string(runes[:max(0, len(runes)-1)])
				default:
					a.command += string(k.Runes)
				}
			} else {
				commands = append(commands, a.chatInput(k))
			}
		} else {
			commands = append(commands, a.promptInput(k))
		}
	}
	return tea.Sequence(commands...)
}

// inputAvailable excludes native approvals, command lines and live terminal input.
func (a *App) inputAvailable() bool {
	if a.pluginDialog != nil {
		return true
	}
	if a.previewMenu() != nil && !a.editing {
		return true
	}
	if a.editing || a.deciding() || a.commandMode {
		return false
	}
	if _, shell := a.shell(); a.popup != nil || shell != nil {
		return a.inputReader() != nil
	}
	return a.focus == "chat" || a.focus == "prompt"
}

// setInputMode changes the native editor mode without sending text or leaving its surface.
func (a *App) setInputMode(mode string) tea.Cmd {
	if !a.inputAvailable() {
		a.notice = "mode changes require an editable or read-only buffer"
		return nil
	}
	if a.pluginDialog != nil && a.pluginDialog.spec.Kind == "select" {
		a.notice = "picker navigation uses native input mappings"
		return nil
	}
	if mode != "normal" && mode != "insert" && mode != "visual" && mode != "visual-line" && mode != "search" {
		a.notice = "invalid input mode: " + mode
		return nil
	}
	editable := a.focus == "prompt" && a.inputReader() == nil
	if view := a.focusedSurfaceView(); a.popup == nil && a.shown.inspection == nil && view != nil {
		editable = a.surfaceBuffers[view.window.BufferID].Editable
	}
	if a.pluginDialog != nil {
		editable = a.pluginDialog.spec.Kind == "input"
	}
	if mode == "insert" && !editable {
		a.notice = "insert mode requires an editable buffer"
		return nil
	}
	if a.focus == "prompt" && a.inputReader() == nil && a.Prompt.Mode == mode && a.Prompt.Pending == "" && a.Prompt.Count == "" {
		return nil
	}
	if a.focus == "chat" && a.inputReader() == nil {
		a.chatZ, a.chatG, a.searchMode = false, false, false
		a.visualMode, a.command, a.chatCount, a.chatMotionPending, a.chatMotionCount = "", "", "", "", ""
	}
	sequence := "<Esc>"
	switch mode {
	case "insert":
		sequence += "i"
	case "visual":
		sequence += "v"
	case "visual-line":
		sequence += "V"
	case "search":
		sequence += "/"
	}
	if m := a.previewMenu(); m != nil {
		a.inputReader().Buffer.Key("esc", "")
		m.Preview.commandMode = false
		sequence = strings.TrimPrefix(sequence, "<Esc>")
		if sequence == "" {
			return nil
		}
	}
	return a.feedInput(sequence)
}

// inputSnapshot reports zero-based editor coordinates and pending native state.
func (a *App) inputSnapshot() map[string]any {
	snapshot := map[string]any{"mode": a.inputMode(), "available": a.inputAvailable()}
	var b *vim.Buffer
	if r := a.inputReader(); r != nil {
		b = r.Buffer
	} else if a.focus == "prompt" {
		b = a.Prompt
	} else if a.focus == "chat" {
		snapshot["row"], snapshot["column"] = a.chatCursor, a.chatColumn
		snapshot["count"], snapshot["pending"] = a.chatCount, a.chatMotionPending
		snapshot["operator_count"], snapshot["pending_g"], snapshot["pending_z"] = a.chatMotionCount, a.chatG, a.chatZ
		snapshot["search"] = a.search
		if a.searchMode {
			snapshot["search"] = a.command
		}
		snapshot["anchor_row"], snapshot["anchor_column"] = a.visualRow, a.visualColumn
	}
	if b != nil {
		left, right := b.Selection()
		snapshot["cursor"], snapshot["selection_start"], snapshot["selection_end"] = b.Pos, left, right
		snapshot["count"], snapshot["pending"], snapshot["search"] = b.Count, b.Pending, b.SearchQuery()
		snapshot["operator_count"] = b.OperatorCount
	}
	return snapshot
}
