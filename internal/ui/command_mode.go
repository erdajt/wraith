package ui

import (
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

// commandKey is one key in command mode: a command after :, or a search of the conversation after /.
func (a *App) commandKey(k tea.KeyMsg) tea.Cmd {
	key := k.String()
	if a.commandMode {
		if cmd, handled := a.completionKey(k); key != "esc" && handled {
			return cmd
		}
	}
	if key == "enter" {
		value := a.command
		if a.commandMode {
			return a.submitCommand(":"+value, commandInputColon)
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
