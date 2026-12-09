package ui

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/erdajt/wraith/internal/fsutil"
	"github.com/erdajt/wraith/internal/session"
)

// sessionCommand handles session navigation, export, retry and terminal restart commands.
func (a *App) sessionCommand(name, arg string) tea.Cmd {
	switch name {
	case "clear", "retry":
		// both replace what the assistant is answering, so an answer under way is stopped first.
		if a.busy && a.onScreen() {
			said := map[string]string{"clear": "a new chat", "retry": "asking again"}[name]
			return a.afterStop(name, said, func() tea.Cmd { return a.sessionCommand(name, arg) })
		}
	}
	switch name {
	case "clear":
		if len(a.queued) > 0 {
			a.notice = "a queued prompt is waiting · press " + a.Config.Keys["cancel"] + " to edit it"
			return nil
		}
		if err := a.Store.Save(a.Session); err != nil {
			a.notice = err.Error()
			return nil
		}

		s := session.New(a.Config.Model)
		s.Directory = a.Directory
		s.Provider = a.Config.Provider
		if err := a.Store.Save(s); err != nil {
			a.notice = err.Error()
			return nil
		}
		a.Session = s
		a.proposal = nil
		a.agentSteps, a.agentReads, a.pendingTool = 0, 0, nil
		a.generation, a.agentStopped = "", true
		a.dropHeld()
		a.thinkingExpanded = map[string]bool{}
		a.resetChatNavigation()
		a.selected = 0
		a.offset = 0
		a.follow = true
		a.resetPrompt("")
		a.pendingPrompt = ""
		a.notice = "new chat · persistent instructions retained"
		return a.probe()
	case "resume":
		if arg != "" {
			return a.resume(arg)
		}
		if a.home != nil {
			return a.watch("")
		}

		list, err := a.Store.ListDirectory(a.Directory)
		if err != nil && len(list) == 0 {
			a.notice = err.Error()
			return nil
		}

		items := []item{}
		for _, s := range list {
			items = append(items, item{s.Title, s.ID, s.Updated.Local().Format("jan 02 15:04") + " · " + s.ID[:8]})
		}
		a.popup = &menu{Kind: "sessions", Title: "saved chats", Items: items}
		if err != nil {
			a.popup.Hints = "unreadable session files skipped · check the status message"
			a.notice = err.Error()
		}
	case "archives":
		paths, err := filepath.Glob(filepath.Join(a.Paths.Data, "archives", a.Session.ID+"-*.json.gz"))
		if err != nil {
			a.notice = err.Error()
			return nil
		}

		items := []item{}
		for _, p := range paths {
			info, err := os.Stat(p)
			if err != nil {
				continue
			}
			items = append(items, item{filepath.Base(p), filepath.Base(p), info.ModTime().Local().Format("jan 02 15:04:05")})
		}
		a.popup = &menu{Kind: "archives", Title: "archives", Hints: "enter forks the original into a new chat", Items: items}
	case "restore":
		return a.restore(arg)
	case "export":
		if arg == "" {
			arg = filepath.Join(a.Paths.Data, "exports", a.Session.ID+"-"+time.Now().Format("20060102-150405")+".md")
		}
		if strings.HasPrefix(arg, "~/") {
			home, _ := os.UserHomeDir()
			arg = filepath.Join(home, arg[2:])
		}

		if err := a.refreshVariables(); err != nil {
			a.notice = err.Error()
			return nil
		}
		b := a.Variables.Redact(Export(a.Session))
		if err := fsutil.Bytes(arg, []byte(b)); err != nil {
			a.notice = err.Error()
		} else {
			a.notice = "exported " + arg
		}
	case "retry":
		if n := len(a.Session.Messages); n > 0 && a.Session.Messages[n-1].Interrupted {
			a.Session.Messages = a.Session.Messages[:n-1]
		}
		if n := len(a.Session.Messages); n == 0 || a.Session.Messages[n-1].Speaker() != "user" {
			a.notice = "no interrupted request to retry"
			return nil
		}
		// asking again is the user's word to go on, with a turn's full allowance.
		a.agentStopped, a.agentSteps, a.agentReads = false, 0, 0
		return a.continueEvidence()
	case "terminal-restart":
		n, err := strconv.Atoi(arg)
		if err != nil || n < 1 || n > 2 {
			a.notice = "usage: /terminal-restart 1 or 2"
			return nil
		}
		if p := a.panes[n-1]; p != nil && p.PTY != nil {
			p.Restarts = 0
			return a.restartExitedTerminal(restartTerminalMsg{Index: n - 1, PTY: p.PTY})
		}
		a.panes[n-1] = nil
		return a.toggleTerminal(n - 1)
	case "quit", "q":
		return a.quit()
	}
	return nil
}
