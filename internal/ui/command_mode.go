package ui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/erdajt/wraith/internal/vim"
)

// typing is what stands in the command row while something is typed after : or /, in whatever has the focus.
func (a *App) typing() (string, bool) {
	switch {
	case a.commandMode:
		return ":" + a.command, true
	case a.searchMode:
		return "/" + a.command, true
	}
	b := a.Prompt
	if view := a.focusedSurfaceView(); view != nil {
		b = view.reader.Buffer
	} else if a.focus != "prompt" {
		return "", false
	}
	return "/" + b.SearchQuery(), b.Mode == "search"
}

// commandLine is what is typed, with its cursor. a line too long for the width loses its start.
func commandLine(text string, width int) string {
	line := clean(text) + "▏"
	cells, end := ansi.StringWidth(line), line
	for drop := cells - width + 1; ansi.StringWidth(end) > width && drop <= cells; drop++ {
		end = ansi.TruncateLeft(line, drop, "…")
	}
	return end
}

// readerMode names the mode of a reader that draws its own last row, and what is typed there.
func readerMode(b *vim.Buffer, width int) string {
	if b.Mode != "search" {
		return b.Status()
	}
	return b.Status() + " · " + commandLine("/"+b.SearchQuery(), width)
}

// laidOver is the buffer of the preview or the text field that lies over the workspace and takes the keys.
func (a *App) laidOver() *vim.Buffer {
	if m := a.previewMenu(); m != nil {
		return m.Preview.readers[m.Preview.active].Buffer
	}
	if d := a.pluginDialog; d != nil && d.spec.Kind == "input" {
		return d.reader.Buffer
	}
	if a.popup != nil {
		return a.popup.Input
	}
	return nil
}

// opensCommands reports whether : begins a command in a buffer.
func opensCommands(b *vim.Buffer) bool {
	return b.Pending == "" && (b.Mode == "normal" || strings.HasPrefix(b.Mode, "visual"))
}

// selectedLines is the range that : begins with in a selection. only a substitution reads it.
const selectedLines = "'<,'>"

// openCommandLine begins to ask for a command, in a buffer with the lines of its selection as the range. it takes the
// count that was typed before.
func (a *App) openCommandLine(b *vim.Buffer) {
	a.commandMode, a.command = true, ""
	if b != nil {
		if b.Count = ""; strings.HasPrefix(b.Mode, "visual") {
			a.command = selectedLines
		}
	}
	a.completionQuery, a.completionIndex = "", 0
}

// substitute runs a line such as %s/old/new/g on the draft or the buffer that has the focus.
func (a *App) substitute(line string) tea.Cmd {
	a.commandMode, a.command = false, ""
	if view := a.focusedSurfaceView(); view != nil {
		if buffer := a.surfaceBuffers[view.window.BufferID]; buffer.Editable {
			return a.editBuffer(view, buffer, ":", line)
		}
	} else if a.focus != "chat" {
		return a.promptKey(":", line)
	}
	a.notice = "this text cannot be changed · :s works in the draft and in buffers for editing"
	return nil
}

// commandKey is one key in command mode: a command after :, or a search of the conversation after /.
func (a *App) commandKey(k tea.KeyMsg) tea.Cmd {
	key := k.String()
	if a.commandMode && key == "enter" && vim.Substitutes(a.command) {
		return a.substitute(a.command)
	}
	if a.commandMode {
		if cmd, handled := a.completionKey(k); key != "esc" && handled {
			return cmd
		}
	}
	if key == "enter" {
		value := a.command
		if a.commandMode {
			return a.submitCommand(":"+strings.TrimPrefix(value, selectedLines), commandInputColon)
		}
		a.command, a.search, a.searchMode = "", value, false
		a.findNext(false)
		return nil
	}

	text := ""
	if k.Type == tea.KeyRunes || k.Type == tea.KeySpace {
		text = string(k.Runes)
	}
	leaves := false
	if a.command, leaves = vim.Line(a.command, key, text); leaves {
		a.commandMode, a.searchMode = false, false
	}
	a.completionQuery, a.completionIndex = a.command, 0
	return nil
}
