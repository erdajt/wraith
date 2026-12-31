package ui

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

type keymapTimeoutMsg uint64

// inputMode identifies the editor that owns unmapped input, including pending vim operators.
func (a *App) inputMode() string {
	if m := a.previewMenu(); m != nil {
		b := m.Preview.readers[m.Preview.active].Buffer
		return "output." + editorMode(b.Mode, b.Pending)
	}
	if a.pluginDialog != nil {
		if a.pluginDialog.spec.Kind == "input" {
			b := a.pluginDialog.reader.Buffer
			return "buffer." + editorMode(b.Mode, b.Pending)
		}
		return "picker"
	}
	if a.popup != nil {
		if b := a.popup.Input; b != nil && a.popup.Kind == "question" {
			return "buffer." + editorMode(b.Mode, b.Pending)
		}
		return "picker"
	}
	if a.commandMode {
		return "command"
	}
	if a.shellFocused() {
		return "terminal"
	}
	if a.searchMode {
		return "chat.search"
	}
	if a.focus == "chat" {
		if view := a.focusedSurfaceView(); view != nil {
			return "buffer." + editorMode(view.reader.Buffer.Mode, view.reader.Buffer.Pending)
		}
		mode := "normal"
		if a.visualMode != "" {
			mode = a.visualMode
		}
		if a.chatG || a.chatZ {
			return "chat.operator"
		}
		return "chat." + editorMode(mode, a.chatMotionPending)
	}
	return "prompt." + editorMode(a.Prompt.Mode, a.Prompt.Pending)
}

// keyOwner identifies the session, window and input surface that owns a sequence.
func (a *App) keyOwner() string {
	if a.onScreen() && a.inspection != nil {
		return fmt.Sprintf("%s:inspection:%p", a.Session.ID, a.inspection)
	}
	popup := ""
	if a.popup != nil {
		popup = a.popup.Kind
	}
	if a.pluginDialog != nil {
		popup = a.pluginDialog.spec.ID
	}
	if view := a.focusedSurfaceView(); view != nil {
		popup += ":" + view.window.BufferID
	}
	return fmt.Sprintf("%s:%d:%s:%s", a.Session.ID, a.windowID, a.focus, popup)
}

// keyScope invalidates pending mappings when input mode changes.
func (a *App) keyScope() string { return a.keyOwner() + ":" + a.inputMode() }

// key resolves user mappings before forwarding unmatched input to its original editor.
func (a *App) key(k tea.KeyMsg) tea.Cmd {
	a.cancelMouseRow()
	if k.Type == tea.KeyEsc && k.Alt {
		k.Alt = false
		return tea.Batch(a.key(k), a.key(k))
	}
	if k.Type == tea.KeyRunes && len(k.Runes) > 1 && !k.Paste && !k.Alt {
		keys := make([]tea.KeyMsg, 0, len(k.Runes))
		for _, r := range k.Runes {
			keys = append(keys, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
		}
		return a.dispatchKeys(queuedKeysMsg{Keys: keys, Owner: a.keyOwner(), Mapped: true})
	}
	key := k.String()
	if key == "ctrl+q" || key == a.Config.Keys["quit"] {
		a.mouseSelection = nil
		a.dropKeys()
		return a.quit()
	}
	if key == "ctrl+c" || key == a.Config.Keys["cancel"] {
		a.mouseSelection = nil
		a.dropKeys()
		if a.windowMaps(key) {
			return a.mapKey(k, false, false)
		}
		return a.cancelInput()
	}
	if m := a.previewMenu(); m != nil && m.Preview.commandMode {
		a.dropKeys()
		return a.previewKey(m, k)
	}
	if key != "esc" || !a.Config.EscapeCancels || !a.normal() {
		a.lastEscape = time.Time{}
	} else if since := time.Since(a.lastEscape); since < time.Duration(a.Config.KeyTimeout)*time.Millisecond {
		a.lastEscape = time.Time{}
		a.dropKeys()
		a.cancelAll()
		return nil
	} else {
		a.lastEscape = time.Now()
	}
	if key == a.Config.Keys["job_background"] && a.popup == nil && a.shown.inspection == nil && a.pluginDialog == nil && !a.shellFocused() && a.waitedHere() {
		a.mouseSelection = nil
		a.dropKeys()
		return a.backgroundWaited()
	}
	if len(a.keyPending) > 0 && a.keyPendingScope != a.keyScope() {
		a.keyPending = nil
		a.notice = "key sequence cancelled after focus changed"
	}
	if k.Paste {
		keys := append(append([]tea.KeyMsg(nil), a.keyPending...), k)
		if a.popup == nil && a.shown.inspection == nil && a.shellFocused() {
			keys = []tea.KeyMsg{k}
		}
		a.keyPending = nil
		return a.replayKeys(keys, a.keyScope())
	}
	return a.mapKey(k, len(a.keyPending) > 0 && a.keyPendingDefault, false)
}

// mapKey resolves one route while keeping fallback chords separate from user mappings.
func (a *App) mapKey(k tea.KeyMsg, defaults, expired bool) tea.Cmd {
	key := k.String()
	scope := a.keyScope()
	if len(a.keyPending) > 0 && scope != a.keyPendingScope {
		a.keyPending = nil
		a.notice = "key sequence cancelled after focus changed"
	}
	live := a.popup == nil && a.shown.inspection == nil && a.shellFocused()
	if len(a.keyPending) > 0 && key == "esc" && !live {
		a.keyPending = nil
		a.notice = "key sequence cancelled"
		return nil
	}
	keys := append(append([]tea.KeyMsg(nil), a.keyPending...), k)
	names := make([]string, len(keys))
	for i, value := range keys {
		names[i] = value.String()
	}
	match := a.lookupSurfaceKeys(names)
	if defaults {
		match = a.keymaps.LookupDefault(a.inputMode(), names)
	}
	if match.Pending && !expired {
		a.keyPending, a.keyPendingScope, a.keyPendingDefault = keys, scope, defaults
		a.keySerial++
		serial := a.keySerial
		if live {
			return tea.Batch(a.holdKey(k), tea.Tick(time.Duration(a.Config.KeyTimeout)*time.Millisecond, func(time.Time) tea.Msg { return keymapTimeoutMsg(serial) }))
		}
		var hints []string
		for _, hint := range match.Hints {
			hints = append(hints, hint.Keys+" "+hint.Description)
		}
		if a.mouseSelection == nil {
			a.hintKeys(strings.Join(hints, " · "))
		}
		return tea.Tick(time.Duration(a.Config.KeyTimeout)*time.Millisecond, func(time.Time) tea.Msg { return keymapTimeoutMsg(serial) })
	}
	a.keyPending = nil
	a.endKeyHint()
	if match.Exact {
		a.dropHeldKeys()
		if match.Action == "focus.next" && len(keys) == 1 {
			if cmd, handled := a.completionKey(k); handled {
				return cmd
			}
		}
		if match.Input != "" {
			return a.typeInput(match.Input)
		}
		return a.runMapped(match.Action)
	}
	if live && len(keys) > 1 {
		a.reconcileShellKeys()
		return a.mapKey(k, false, false)
	}
	if defaults {
		return a.dispatchKeys(queuedKeysMsg{Keys: keys, Owner: a.keyOwner(), Raw: true})
	}
	return a.replayKeys(keys, scope)
}

// runMapped runs the action of a key. a selection of the mouse ends before it, unless the action takes it.
func (a *App) runMapped(action string) tea.Cmd {
	if action != "selection.pin" {
		a.mouseSelection = nil
	}
	return a.runAction(action, "")
}

// hintKeys shows what may follow the keys typed so far.
func (a *App) hintKeys(hint string) {
	if a.keyHint == "" || a.notice != a.keyHint {
		a.keyHintCovers = a.notice
	}
	a.notice, a.keyHint = hint, hint
}

// endKeyHint takes the hint away once its sequence ended, and brings back what it covered.
func (a *App) endKeyHint() {
	if a.keyHint != "" && a.notice == a.keyHint {
		a.notice = a.keyHintCovers
	}
	a.keyHint = ""
}

// dropKeys gives up the keys typed so far, for a key that means the same after any others.
func (a *App) dropKeys() {
	a.keyPending = nil
	a.endKeyHint()
}

// replayKeys forwards a failed sequence once without remapping or crossing focus boundaries.
func (a *App) replayKeys(keys []tea.KeyMsg, scope string) tea.Cmd {
	if a.keyScope() != scope {
		return nil
	}
	return a.dispatchKeys(queuedKeysMsg{Keys: keys, Owner: a.keyOwner()})
}

// keymapTimeout resolves an ambiguous exact match or replays an incomplete prefix once.
func (a *App) keymapTimeout(serial uint64) tea.Cmd {
	if serial != a.keySerial || len(a.keyPending) == 0 {
		return nil
	}
	keys, scope, defaults := a.keyPending, a.keyPendingScope, a.keyPendingDefault
	a.keyPending = nil
	a.endKeyHint()
	if a.keyScope() != scope {
		a.notice = "key sequence cancelled after focus changed"
		return nil
	}
	names := make([]string, len(keys))
	for i, key := range keys {
		names[i] = key.String()
	}
	match := a.lookupSurfaceKeys(names)
	if defaults {
		match = a.keymaps.LookupDefault(a.inputMode(), names)
	}
	if a.popup == nil && a.shown.inspection == nil && a.shellFocused() && !match.Exact {
		return nil
	}

	a.cancelMouseRow()
	if match.Exact {
		a.dropHeldKeys()
		if match.Action == "focus.next" && len(keys) == 1 {
			if cmd, handled := a.completionKey(keys[0]); handled {
				return cmd
			}
		}
		if match.Input != "" {
			return a.typeInput(match.Input)
		}
		return a.runMapped(match.Action)
	}
	return a.dispatchKeys(queuedKeysMsg{Keys: keys, Owner: a.keyOwner(), Raw: defaults, Expired: true})
}

// normal reports whether the keys go to the prompt or the conversation in normal mode, with nothing begun.
func (a *App) normal() bool {
	if a.shown.inspection != nil || a.popup != nil || a.lent != nil || a.pluginDialog != nil || a.editing || a.commandMode || a.searchMode || len(a.keyPending) > 0 || a.focusedSurfaceView() != nil {
		return false
	}
	switch a.focus {
	case "chat":
		return a.visualMode == "" && a.chatMotionPending == "" && a.chatCount == ""
	case "prompt":
		return a.Prompt.Mode == "normal" && a.Prompt.Pending == "" && a.Prompt.Count == ""
	}
	return false
}

// cancelAll ends the reply being written and stops every conversation the user's own started.
func (a *App) cancelAll() {
	root, stopped := a.root(), 0
	asked := root.held != nil || root.taken() != nil
	live := !root.agentStopped
	for _, c := range a.background {
		if c.Session.Parent == root.Session.ID && !c.ended && c.ending == "" {
			a.stopConversation(c, byUser)
			stopped++
		}
	}
	a.within(root, func() tea.Cmd {
		if stopped > 0 {
			a.stopAgent("user")
		} else {
			a.interrupt()
		}
		a.queuedDraft = a.queuedDraft || !a.onScreen() && len(a.queued) > 0
		a.restoreQueued()
		if a.cancel != nil {
			a.cancel()
		}
		return nil
	})
	switch {
	case stopped == 1:
		a.shown.notice = "cancelled · 1 conversation beside yours stopped"
	case stopped > 1:
		a.shown.notice = fmt.Sprintf("cancelled · %d conversations beside yours stopped", stopped)
	case root.busy:
		a.shown.notice = "cancelling…"
	case asked || live && root.agentStopped:
		a.shown.notice = "cancelled"
	}
}

// cancelInput keeps cancellation available even when the configurable binding changes.
func (a *App) cancelInput() tea.Cmd {
	if a.onScreen() && a.inspection != nil {
		if d := a.drafts; d == nil || d.attempt != a.inspection.Preview.draft.attempt || d.status != "" || a.streamStopped || a.ended {
			return a.closePreview(a.inspection)
		}
	}
	if a.pluginDialog != nil {
		return a.finishPluginDialog(map[string]any{"cancelled": true, "reason": "cancelled"})
	}
	if a.popup == nil && a.shown.inspection == nil && a.shellFocused() {
		return a.terminalKey(tea.KeyMsg{Type: tea.KeyCtrlC})
	}
	if view := a.focusedSurfaceView(); a.popup == nil && a.shown.inspection == nil && view != nil {
		a.macros.Key(view.reader.Buffer, "esc", "")
		a.commandMode = false
		return nil
	}
	a.interrupt()
	a.restoreQueued()
	if a.cancel != nil && a.busy {
		a.cancel()
		a.notice = "cancelling…"
	} else {
		a.commandMode, a.searchMode = false, false
		a.macros.Key(a.Prompt, "esc", "")
	}
	return nil
}
