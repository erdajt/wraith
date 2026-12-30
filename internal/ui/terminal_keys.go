package ui

import (
	"errors"
	"strings"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/terminal"
)

// holdKey keeps the key of an unfinished mapping back from the shell. a program that draws the whole screen gets it at
// once: it reads an escape that comes together with the next key as alt.
func (a *App) holdKey(k tea.KeyMsg) tea.Cmd {
	_, p := a.shell()
	if p == nil || p.Screen.Alternate() || p.PasteID != "" {
		return a.terminalKey(k)
	}
	p.Held = append(p.Held, k)
	return nil
}

// dropHeldKeys forgets the keys a mapping used up.
func (a *App) dropHeldKeys() {
	for _, p := range a.shells {
		p.Held = nil
	}
}

// reconcileShellKeys gives a shell the keys that were held back from it once no mapping waits for more of them.
func (a *App) reconcileShellKeys() {
	_, focused := a.shell()
	for _, p := range a.shells {
		if p != focused || len(a.keyPending) == 0 || a.keyPendingScope != a.keyScope() {
			a.giveKeys(p)
		}
	}
}

// giveKeys types the keys that were held back from a shell.
func (a *App) giveKeys(p *pane) {
	keys := p.Held
	p.Held = nil
	if p.PTY == nil || p.Err != "" {
		return
	}
	for _, k := range keys {
		if err := p.PTY.Write(terminal.Key(k, p.Screen.Application, p.Screen.Bracketed)); err != nil {
			a.notice = err.Error()
			return
		}
	}
}

// terminalKey routes a key to the focused shell, or withdraws the text a package is putting on its line.
func (a *App) terminalKey(k tea.KeyMsg) tea.Cmd {
	key := k.String()
	_, p := a.shell()
	if p == nil || p.PTY == nil || p.Err != "" {
		return nil
	}
	a.giveKeys(p)
	if p.PasteID != "" {
		if key == "esc" || key == "ctrl+c" {
			p.PTY.CancelPaste(p.PasteID)
			a.notice = "insertion cancellation requested · awaiting shell acknowledgement"
			if key == "ctrl+c" {
				if err := p.PTY.Write([]byte{3}); err != nil {
					a.notice = err.Error()
				}
			}
		} else {
			a.notice = "waiting for insertion acknowledgement · ctrl+c interrupts; restarting the shell resets it"
		}
		return nil
	}
	if key == "shift+pgup" {
		p.Screen.Scroll(p.Screen.Height / 2)
		return nil
	}
	if key == "shift+pgdown" {
		p.Screen.Scroll(-p.Screen.Height / 2)
		return nil
	}
	p.Screen.Offset = 0
	if err := p.PTY.Write(terminal.Key(k, p.Screen.Application, p.Screen.Bracketed)); err != nil {
		a.notice = err.Error()
	}
	return nil
}

// pastedInput encodes a text for a shell's line, where nothing of it may run before the user sees it.
func pastedInput(command string, bracketed bool) ([]byte, error) {
	for _, char := range command {
		if unicode.IsControl(char) && char != '\n' && char != '\t' {
			return nil, errors.New("the text holds characters a terminal acts on; edit it first")
		}
	}

	if bracketed {
		return []byte("\x1b[200~" + command + "\x1b[201~"), nil
	}
	if strings.Contains(command, "\n") {
		return nil, errors.New("this shell runs each line it is given at once, so it takes one line only")
	}
	return []byte(command), nil
}
