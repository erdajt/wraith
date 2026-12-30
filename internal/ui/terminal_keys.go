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
	if p == nil || p.Screen.Alternate() || p.Pending != "" || p.PasteID != "" {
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

// terminalKey routes a key to the focused shell or to the command staged for it.
func (a *App) terminalKey(k tea.KeyMsg) tea.Cmd {
	key := k.String()
	id, p := a.shell()
	if p == nil || p.PTY == nil || p.Err != "" {
		return nil
	}
	a.giveKeys(p)
	if p.PasteID != "" {
		if key == "esc" || key == "ctrl+c" {
			p.PTY.CancelPaste(p.PasteID)
			p.PasteCancelled = true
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
	if p.Pending != "" {
		switch key {
		case "enter":
			if p.PTY.Pastes != nil {
				return a.insertSaved(id)
			}
			data, err := stagedInput(p.Pending, p.Screen.Bracketed)
			if err != nil {
				a.notice = err.Error()
				return nil
			}
			if err := p.PTY.Write(data); err != nil {
				p.PasteID = "manual-write-error"
				a.notice = err.Error() + " · insertion outcome unknown; restart the shell before retrying"
			} else {
				a.notice = "command inserted into shell; review it, then press enter to execute"
				p.Pending = ""
			}
		case "ctrl+c":
			if err := p.PTY.Write([]byte{3}); err != nil {
				a.notice = err.Error()
			} else {
				a.notice = "shell input interrupted · enter retries insertion; snippet retained"
			}
		case "esc":
			p.Pending = ""
			a.notice = "staged command dismissed"
		case "r":
			return a.runOwn(p.Pending, "edited-block")
		case "e":
			return a.editStaged(id)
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

// stagedInput encodes a reviewable paste, rejecting control bytes and unsafe multiline staging.
func stagedInput(command string, bracketed bool) ([]byte, error) {
	for _, char := range command {
		if unicode.IsControl(char) && char != '\n' && char != '\t' {
			return nil, errors.New("command contains terminal control bytes; edit before staging")
		}
	}

	if bracketed {
		return []byte("\x1b[200~" + command + "\x1b[201~"), nil
	}
	if strings.Contains(command, "\n") {
		return nil, errors.New("shell has no bracketed paste; use the block run action for multiline commands")
	}
	return []byte(command), nil
}
