package ui

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/plugin"
	"github.com/erdajt/wraith/internal/terminal"
)

const (
	adriftGrace       = 5 * time.Second
	terminalTextLimit = 192 << 10
)

// shell is the terminal whose window has the keys, and the buffer it runs for.
func (a *App) shell() (string, *pane) {
	view := a.focusedSurfaceView()
	if view == nil || a.commandMode {
		return "", nil
	}
	return view.window.BufferID, a.shells[view.window.BufferID]
}

// shellFocused reports whether a shell has the keys.
func (a *App) shellFocused() bool {
	id, p := a.shell()
	if p != nil {
		a.lastShell = id
	}
	return p != nil
}

// leaveSideShell gives the focus key back to the conversation when the keys leave a shell beside it.
func (a *App) leaveSideShell() {
	view := a.focusedSurfaceView()
	if _, shell := a.shell(); shell == nil || view.window.Kind != "split" {
		return
	}
	var first uint64
	for id, other := range a.windows {
		if other.surface == nil && (first == 0 || id < first) {
			first = id
		}
	}
	if first != 0 {
		a.windowID, a.conversationView = first, a.windows[first]
	}
}

// settleShells runs a shell for every terminal buffer and ends the ones whose buffer is gone.
func (a *App) settleShells() tea.Cmd {
	var commands []tea.Cmd
	for id, p := range a.shells {
		if buffer, ok := a.surfaceBuffers[id]; !ok || buffer.Terminal == nil {
			delete(a.shells, id)
			commands = append(commands, a.answerPaste(p, "failed", "the terminal was closed"))
			if p.PTY != nil {
				p.PTY.Close()
			}
		}
	}
	ids := make([]string, 0, len(a.surfaceBuffers))
	for id, buffer := range a.surfaceBuffers {
		if buffer.Terminal != nil && a.shells[id] == nil {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	for _, id := range ids {
		commands = append(commands, a.startShell(a.surfaceBuffers[id]))
	}
	a.adrift = slices.DeleteFunc(a.adrift, func(p *pane) bool {
		gone := a.plugins == nil || time.Since(p.Adrift) > adriftGrace && a.plugins.Surfaces().OwnerLease(p.Owner) == ""
		if gone {
			p.PTY.Close()
		}
		return gone
	})
	if id, shell := a.shell(); shell != nil {
		commands = append(commands, a.takeSnippet(id))
	}
	return tea.Batch(commands...)
}

// begun is a terminal buffer's shell, started now when its buffer was opened by the callback that asks for it.
func (a *App) begun(id string) (*pane, tea.Cmd, bool) {
	if p := a.shells[id]; p != nil {
		return p, nil, false
	}
	buffer, ok := a.surfaceBuffers[id]
	if !ok || buffer.Terminal == nil {
		return nil, nil, false
	}
	cmd := a.startShell(buffer)
	return a.shells[id], cmd, true
}

// castAdrift keeps the running shells of a runtime that is being replaced, for the buffers that name them again.
func (a *App) castAdrift() {
	for id, p := range a.shells {
		delete(a.shells, id)
		if p.PTY != nil && p.Err == "" {
			p.Adrift = time.Now()
			a.adrift = append(a.adrift, p)
		} else if p.PTY != nil {
			p.PTY.Close()
		}
	}
}

// startShell gives a terminal buffer its shell: the one a reload set adrift under that name, or a new one.
func (a *App) startShell(buffer plugin.SurfaceBuffer) tea.Cmd {
	if a.shells == nil {
		a.shells = map[string]*pane{}
	}
	for i, p := range a.adrift {
		if p.Owner == buffer.Owner && p.Name == buffer.Name {
			a.adrift = slices.Delete(a.adrift, i, i+1)
			a.shells[buffer.ID] = p
			return a.takeSnippet(buffer.ID)
		}
	}
	for len(a.adrift) > 0 && len(a.shells)+len(a.adrift) >= plugin.MaxTerminals {
		a.adrift[0].PTY.Close()
		a.adrift = a.adrift[1:]
	}
	p := &pane{Owner: buffer.Owner, Name: buffer.Name, Spec: *buffer.Terminal, Screen: terminal.NewScreen(80, 24, a.scrollback(*buffer.Terminal))}
	a.shells[buffer.ID] = p
	return tea.Batch(a.launch(buffer.ID, p), a.takeSnippet(buffer.ID))
}

// scrollback is the history a terminal keeps: what it asked for, or the configured depth.
func (a *App) scrollback(spec plugin.SurfaceTerminal) int {
	if spec.Scrollback > 0 {
		return spec.Scrollback
	}
	return a.Config.Terminal.Scrollback
}

// launch starts a pane's process with the private-variable environment, or leaves the pane saying why it could not.
func (a *App) launch(id string, p *pane) tea.Cmd {
	if a.demo {
		p.Err = "shells are disabled in demo mode"
		return nil
	}
	err := a.refreshVariables()
	if p.waits = errors.Is(err, errValuesUnknown); p.waits {
		p.Err = errValuesAsked.Error()
		return a.openValues()
	}
	if err != nil {
		p.Err = err.Error()
		return nil
	}
	command, dir := p.Spec.Command, p.Spec.Directory
	if len(command) == 0 {
		command = a.Config.Shell
	}
	if dir == "" {
		dir = a.Config.Terminal.Directory
	}
	if strings.HasPrefix(dir, "~/") {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, dir[2:])
	}
	process, err := terminal.Start(command, dir, p.Screen.Width, p.Screen.Height, a.Variables.Environment()...)
	if err != nil {
		p.Err = "shell: " + err.Error()
		return nil
	}
	p.PTY, p.Started, p.Err = process, time.Now(), ""
	return a.readTerminal(id)
}

// readTerminal waits for one terminal event or application shutdown.
func (a *App) readTerminal(id string) tea.Cmd {
	return a.readShell(id, a.shells[id].PTY)
}

// holder is the buffer a running shell belongs to now, which a reload changes; none while the shell is adrift.
func (a *App) holder(id string, running *terminal.PTY) string {
	if p := a.shells[id]; p != nil && p.PTY == running {
		return id
	}
	for id, p := range a.shells {
		if p.PTY == running {
			return id
		}
	}
	return ""
}

// drifted keeps an adrift shell's screen and staged command current, so the buffer that adopts it misses nothing.
func (a *App) drifted(running *terminal.PTY, output *terminalMsg, paste *pasteMsg) tea.Cmd {
	at := slices.IndexFunc(a.adrift, func(p *pane) bool { return p.PTY == running })
	if at < 0 {
		return nil
	}
	p := a.adrift[at]
	switch {
	case output != nil && (!output.Open || output.Event.Err != nil):
		a.adrift = slices.Delete(a.adrift, at, at+1)
		running.Close()
		return nil
	case output != nil:
		if reply := p.Screen.Feed(output.Event.Data); len(reply) > 0 {
			_ = running.Write(reply)
		}
	case !paste.Open:
		running.Pastes = nil
		if p.Paste != nil {
			p.Paste, p.PasteID = nil, ""
		}
	case paste.Event.ID == p.PasteID:
		p.Paste = nil
		if p.PasteID = ""; paste.Event.Status == "inserted" {
			p.Pending = ""
		}
	}
	return a.readShell("", running)
}

// readShell waits for what a shell prints or acknowledges next.
func (a *App) readShell(id string, p *terminal.PTY) tea.Cmd {
	if p == nil {
		return nil
	}
	return func() tea.Msg {
		select {
		case event, ok := <-p.Pastes:
			return pasteMsg{ID: id, PTY: p, Event: event, Open: ok}
		case event, ok := <-p.Events:
			return terminalMsg{ID: id, PTY: p, Event: event, Open: ok}
		case <-a.done:
			return nil
		}
	}
}

// fitShell gives a shell the size of the window that shows it.
func (a *App) fitShell(p *pane, width, height int) {
	if width < 2 || height < 1 || p.Screen.Width == width && p.Screen.Height == height {
		return
	}
	p.Screen.Resize(width, height)
	if p.PTY != nil {
		if err := p.PTY.Resize(width, height); err != nil && p.Err == "" {
			a.notice = err.Error()
		}
	}
}

// shellShown reports whether a window shows the terminal buffer.
func (a *App) shellShown(id string) bool {
	for _, view := range a.windows {
		if view.surface != nil && view.surface.window.BufferID == id {
			return true
		}
	}
	return false
}

// terminalItems lists every shell for an extension: its buffer, whether it runs and what it last said of itself.
func (a *App) terminalItems() []any {
	ids := make([]string, 0, len(a.shells))
	for id := range a.shells {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	focused, _ := a.shell()
	items := []any{}
	for index, id := range ids {
		p := a.shells[id]
		items = append(items, map[string]any{
			"id": fmt.Sprintf("terminal:%s:%d:%d", id, p.Started.UnixNano(), p.Restarts), "buffer": id, "name": p.Name, "owner": p.Owner,
			"index": index, "generation": p.Restarts, "visible": a.shellShown(id), "running": p.PTY != nil && p.Err == "",
			"width": p.Screen.Width, "height": p.Screen.Height, "started": p.Started.UnixMilli(), "focused": id == focused, "error": p.Err, "exited": p.Exited, "staged": p.Pending != "",
		})
	}
	return items
}
